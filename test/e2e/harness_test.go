//go:build integration

// Package e2e runs crate against PostgreSQL, an embedded NATS server and an S3
// storage: users and machines call it over HTTP with ward's tokens and send
// their files straight to the storage, backends use the SDK, ward tells of
// deletions, and the app's webhook is the SDK's receiver.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/crate/event"
	"github.com/luminyra/crate/internal/adapter/storage/s3test"
	"github.com/luminyra/crate/internal/crate"
	cratesdk "github.com/luminyra/crate/sdk/go"
	"github.com/luminyra/hail"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/silo"
	"github.com/nats-io/nats-server/v2/server"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

const (
	issuer  = "https://ward.test"
	shopKey = "crate_sk_SHOPSHOPSHOPSHOPSHOPSHOPSH"
	blogKey = "crate_sk_BLOGBLOGBLOGBLOGBLOGBLOGBL"
	// consoleApp is the ward app that operators sign in to.
	consoleApp = "ops"
	mib        = 1 << 20
)

type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// natsServer is a NATS server with JetStream, on an address and with a store
// that stay the same when it is stopped and started again.
type natsServer struct {
	port int
	dir  string
	s    *server.Server
}

// newNATS returns a server for the test that has not started. Its port is
// below those that systems give to clients and to listeners on port 0: while
// nothing listens on it, one of those might take it.
func newNATS(t testing.TB) *natsServer {
	t.Helper()
	for range 100 {
		port := 20000 + rand.IntN(10000)
		l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			continue
		}
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		n := &natsServer{port: port, dir: t.TempDir()}
		t.Cleanup(n.stop)
		return n
	}
	t.Fatal("no free port")
	return nil
}

func (n *natsServer) url() string { return "nats://127.0.0.1:" + strconv.Itoa(n.port) }

func (n *natsServer) start(t testing.TB) {
	t.Helper()
	s, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: n.port, JetStream: true, StoreDir: n.dir, NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go s.Start()
	if !s.ReadyForConnections(10 * time.Second) {
		t.Fatal("NATS did not start")
	}
	n.s = s
}

func (n *natsServer) stop() {
	if n.s != nil {
		n.s.Shutdown()
		n.s.WaitForShutdown()
		n.s = nil
	}
}

// bucket returns the storage of the test: the S3 server that
// CRATE_TEST_S3_ENDPOINT, _BUCKET, _ACCESS_KEY_ID and _SECRET_ACCESS_KEY name,
// such as a SeaweedFS, or else one in this process.
func bucket(t testing.TB) silo.Config {
	t.Helper()
	if endpoint := os.Getenv("CRATE_TEST_S3_ENDPOINT"); endpoint != "" {
		return silo.Config{
			Endpoint: endpoint, Region: silo.DefaultRegion, Bucket: os.Getenv("CRATE_TEST_S3_BUCKET"),
			AccessKeyID: os.Getenv("CRATE_TEST_S3_ACCESS_KEY_ID"), SecretAccessKey: os.Getenv("CRATE_TEST_S3_SECRET_ACCESS_KEY"), PathStyle: true,
		}
	}
	return s3test.New(t).Config()
}

// receiver is the shop's webhook endpoint, built on the SDK.
type receiver struct {
	mu     sync.Mutex
	events []string
}

func (r *receiver) add(s string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, s)
	return nil
}

func (r *receiver) wait(t testing.TB, want string) {
	t.Helper()
	eventually(t, "webhook event "+want, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return slices.Contains(r.events, want)
	})
}

// fakeWard serves what crate asks ward for over HTTP: its keys, the names of
// its apps, and whether a secret key, sk_<app>, is one of an app's.
type fakeWard struct {
	*httptest.Server
	mu   sync.Mutex
	apps map[string]string // their names by ID.
	down bool
}

func newWard(t testing.TB, keys http.Handler) *fakeWard {
	t.Helper()
	w := &fakeWard{apps: map[string]string{"shop": "Shop", "blog": "", "news": "News", consoleApp: "Console", keptApp: "Kept"}}
	mux := http.NewServeMux()
	mux.Handle("GET /.well-known/jwks.json", keys)
	mux.HandleFunc("GET /oauth2/apps", func(rw http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.down {
			http.Error(rw, "down", http.StatusBadGateway)
			return
		}
		found := []map[string]string{}
		for _, id := range r.URL.Query()["app_id"] {
			if name, ok := w.apps[id]; ok {
				found = append(found, map[string]string{"app_id": id, "name": name, "icon_url": "https://ward.test/" + id + "/128.png"})
			}
		}
		_ = json.NewEncoder(rw).Encode(map[string]any{"apps": found})
	})
	mux.HandleFunc("POST /oauth2/revoke", func(rw http.ResponseWriter, r *http.Request) {
		if app := r.PostFormValue("client_id"); r.PostFormValue("client_secret") != "sk_"+app {
			rw.WriteHeader(http.StatusUnauthorized)
			_, _ = rw.Write([]byte(`{"error":"invalid_client"}`))
		}
	})
	w.Server = httptest.NewServer(mux)
	t.Cleanup(w.Close)
	return w
}

// stop has ward answer nothing about apps, or answer again.
func (w *fakeWard) stop(down bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.down = down
}

// delete has ward know an app no longer.
func (w *fakeWard) delete(app string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.apps, app)
}

// env is a running crate with its dependencies.
type env struct {
	t          testing.TB
	signer     *seal.Signer
	hook       *receiver
	s3         *silo.Client
	s3Secret   string
	addrs      map[string]net.Addr
	shop, blog *cratesdk.Client
	database   string // the URL of the test's own
	js         jetstream.JetStream
	nc         *natsgo.Conn
	log        *logBuffer
	config     string // the path of the configuration
	wardHook   hail.Secret
	ward       *fakeWard
	sweep      time.Duration // the AppSweep of what run starts.
}

// start runs crate for the apps shop and blog, whose users ward keeps in one
// pool.
func start(t testing.TB) *env {
	t.Helper()
	return startWith(t, `[console]
app = "`+consoleApp+`"
cors_origins = ["https://console.test"]
`)
}

// startWith is start with more settings, in place of the console's, and moved,
// more of the file that crate import reads.
func startWith(t testing.TB, settings string, moved ...string) *env {
	t.Helper()
	nats := newNATS(t)
	nats.start(t)
	return startOn(t, nats, settings, moved...)
}

// startOn is startWith on a NATS server that need not have started.
func startOn(t testing.TB, nats *natsServer, settings string, moved ...string) *env {
	t.Helper()
	natsURL, s3 := nats.url(), bucket(t)
	signingKey, err := seal.GenerateKey("EdDSA")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(signingKey)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: issuer, Keys: ring, Type: "at+jwt"})
	if err != nil {
		t.Fatal(err)
	}

	e := &env{t: t, ward: newWard(t, ring.Handler(time.Minute)), signer: signer, hook: &receiver{}, log: &logBuffer{}, wardHook: hail.NewSecret(), s3Secret: s3.SecretAccessKey}
	if e.s3, err = silo.New(s3); err != nil {
		t.Fatal(err)
	}
	hookSecret := hail.NewSecret()
	handler, err := cratesdk.Webhook{
		Secrets: []string{hookSecret.Encode()},
		FileCompleted: func(_ context.Context, m event.Message[event.FileCompletedData]) error {
			return e.hook.add("completed " + m.Data.AppID + " " + m.Data.Key)
		},
		FileDeleted: func(_ context.Context, m event.Message[event.FileDeletedData]) error {
			return e.hook.add("deleted " + m.Data.AppID + " " + m.Data.Key + " " + string(m.Data.Reason))
		},
	}.Handler()
	if err != nil {
		t.Fatal(err)
	}
	hooks := httptest.NewServer(handler)
	t.Cleanup(hooks.Close)

	variants, imgproxy := "", ""
	if u := os.Getenv("CRATE_TEST_IMGPROXY_URL"); u != "" {
		variants = `variants = { thumb = { resize = "fill", width = 20, height = 20, format = "webp" }, small = { resize = "fit", width = 30, format = "png" } }`
		imgproxy = fmt.Sprintf("[imgproxy]\nurl = %q\nkey = %q\nsalt = %q\n", u, os.Getenv("CRATE_TEST_IMGPROXY_KEY"), os.Getenv("CRATE_TEST_IMGPROXY_SALT"))
	}
	e.database = casktest.URL(t, "CRATE_TEST_DATABASE_URL")
	old := fmt.Sprintf(`
[[apps]]
id = "shop"
keys = ["%[1]s"]
limits = { daily_uploads = 20, daily_bytes = 104857600 }
webhook = { enabled = true, url = "%[3]s", secrets = ["%[4]s"] }

[[apps.purposes]]
name = "avatar"
uploaders = ["users", "machines"]
downloads = "app"
types = { "image/png" = 20971520 }
%[5]s

[[apps.purposes]]
name = "contract"
uploaders = ["users"]
downloads = "backend"
types = { "application/pdf" = 104857600 }
on_uploader_deleted = "keep"

[[apps]]
id = "blog"
keys = ["%[2]s"]
limits = { daily_uploads = 20, daily_bytes = 104857600 }

[[apps.purposes]]
name = "avatar"
uploaders = ["users"]
downloads = "app"
types = { "image/png" = 1048576 }

%[6]s`, shopKey, blogKey, hooks.URL, hookSecret.Encode(), variants, strings.Join(moved, "\n"))
	config := fmt.Sprintf(`
[secrets]
key = "%[1]s"

[auth]
issuer = "%[2]s"
jwks_url = "%[3]s/.well-known/jwks.json"

[ward.events]
enabled = true

[ward.webhook]
secrets = ["%[4]s"]

[database]
url = "%[5]s"

[storage]
endpoint = "%[6]s"
region = "%[7]s"
bucket = "%[8]s"
buckets = ["archive"]
access_key_id = "%[9]s"
secret_access_key = "%[10]s"
path_style = true

[upload]
single_up_to = 6291456
part_size = 5242880

[clean_up]
interval = "100ms"

[nats]
url = "%[11]s"

[events]
enabled = true
interval = "50ms"

[webhooks]
allow_networks = ["127.0.0.1/32"]

[http]
addr = "127.0.0.1:0"

[grpc]
addr = "127.0.0.1:0"

[internal]
addr = "127.0.0.1:0"

[log]
level = "debug"

[lifecycle]
shutdown_timeout = "10s"

%[12]s`, safe.GenerateKey(), issuer, e.ward.URL, e.wardHook.Encode(), e.database, s3.Endpoint, s3.Region, s3.Bucket, s3.AccessKeyID, s3.SecretAccessKey,
		natsURL, imgproxy+settings)
	dir := t.TempDir()
	e.config = filepath.Join(dir, "crate.toml")
	before := filepath.Join(dir, "old.toml")
	for path, text := range map[string]string{e.config: config, before: old} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var said strings.Builder
	if err := crate.Import(t.Context(), []string{before, "-yes", "-config", e.config}, e.options(), &said); err != nil {
		t.Fatalf("import: %v\n%s", err, said.String())
	}
	e.run()
	if e.nc, err = natsgo.Connect(natsURL, natsgo.RetryOnFailedConnect(true), natsgo.MaxReconnects(-1), natsgo.ReconnectWait(100*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.nc.Close)
	if e.js, err = jetstream.New(e.nc); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) options() crate.Options {
	return crate.Options{Version: "test", Log: e.log, Lookup: func(string) (string, bool) { return "", false }}
}

// run starts crate with the configuration of e until the test ends.
func (e *env) run() {
	t := e.t
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	started, done := make(chan map[string]net.Addr, 1), make(chan error, 1)
	go func() {
		o := e.options()
		o.Started, o.AppSweep = func(a map[string]net.Addr) { started <- a }, e.sweep
		done <- crate.Run(ctx, []string{"-config", e.config}, o)
	}()
	select {
	case e.addrs = <-started:
	case err := <-done:
		cancel()
		t.Fatalf("crate did not start: %v\n%s", err, e.log)
	case <-time.After(30 * time.Second):
		cancel()
		t.Fatalf("crate did not start in time\n%s", e.log)
	}
	t.Cleanup(func() {
		http.DefaultClient.CloseIdleConnections()
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("crate stopped with %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Error("crate did not stop")
		}
		if t.Failed() {
			t.Log(e.log)
		}
	})
	for key, client := range map[string]**cratesdk.Client{shopKey: &e.shop, blogKey: &e.blog} {
		c, err := cratesdk.Dial(cratesdk.ClientConfig{Address: e.addrs["grpc"].String(), Key: key, Insecure: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		*client = c
	}
}

// token is an access token of a user or machine of app, as ward issues it.
func (e *env) token(app, subject string) string {
	e.t.Helper()
	tok, err := e.signer.Sign(context.Background(), seal.Token{Subject: subject, Audience: []string{app}, TTL: time.Hour, Extra: map[string]any{"sid": "s-1"}})
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

// operator is an access token of the console's app for someone with roles.
func (e *env) operator(user string, roles ...string) string {
	e.t.Helper()
	tok, err := e.signer.Sign(context.Background(), seal.Token{Subject: user, Audience: []string{consoleApp}, TTL: time.Hour, Extra: map[string]any{
		"sid": "s-1", "roles": roles, "preferred_username": "name-of-" + user,
	}})
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

// answer is what the HTTP API answered.
type answer struct {
	status int
	body   []byte
}

// reason is that of an error.
func (a answer) reason() string {
	var e struct {
		Reason  string `json:"reason"`
		Details []struct {
			Reason string `json:"reason"`
			Domain string `json:"domain"`
		} `json:"details"`
	}
	_ = json.Unmarshal(a.body, &e)
	for _, d := range e.Details {
		if d.Reason != "" {
			return d.Reason
		}
	}
	return e.Reason
}

// call makes an HTTP call of the API and decodes the answer into out.
func (e *env) call(method, path, auth string, header http.Header, body, out any) answer {
	e.t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(e.t.Context(), method, "http://"+e.addrs["http"].String()+path, reader)
	if err != nil {
		e.t.Fatal(err)
	}
	maps.Copy(req.Header, header)
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(resp.Body)
	if out != nil && resp.StatusCode < 300 {
		if err := json.Unmarshal(data, out); err != nil {
			e.t.Fatalf("%s %s: %v: %s", method, path, err, data)
		}
	}
	return answer{resp.StatusCode, data}
}

// The JSON of the API, as a web or mobile client reads it.
type (
	fileJSON struct {
		Key, Uploader, Purpose, Name, ContentType, Size, Sha256, Status, CreateTime, CompleteTime, ExpireTime string
	}
	uploadJSON struct {
		File      fileJSON
		PartCount int
		PartSize  string
		Parts     []partJSON
	}
	partJSON struct {
		Number       int
		Offset, Size json.Number
		Method, URL  string
		Headers      map[string]string
	}
	downloadsJSON struct {
		Downloads []struct {
			File        fileJSON
			URL         string
			ExpireTime  time.Time
			VariantUrls map[string]string
		}
	}
	listJSON struct {
		Files         []fileJSON
		NextPageToken string
	}
)

// upload uploads data as a client does: create, send each part, complete.
func (e *env) upload(token, purpose, contentType string, data []byte) fileJSON {
	e.t.Helper()
	var up uploadJSON
	if a := e.call("POST", "/v1/files/uploads", token, nil, map[string]any{"purpose": purpose, "contentType": contentType, "size": len(data)}, &up); a.status != http.StatusOK {
		e.t.Fatalf("create: %d %s", a.status, a.body)
	}
	for _, p := range up.Parts {
		if code := e.send(p, data); code != http.StatusOK {
			e.t.Fatalf("part %d: %d", p.Number, code)
		}
	}
	var f fileJSON
	if a := e.call("POST", "/v1/files/"+up.File.Key+":complete", token, nil, map[string]any{}, &f); a.status != http.StatusOK {
		e.t.Fatalf("complete: %d %s", a.status, a.body)
	}
	return f
}

// send sends the bytes of data that p holds to the storage.
func (e *env) send(p partJSON, data []byte) int {
	e.t.Helper()
	offset, err := p.Offset.Int64()
	if err != nil && p.Offset != "" {
		e.t.Fatal(err)
	}
	size, err := p.Size.Int64()
	if err != nil {
		e.t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(e.t.Context(), p.Method, p.URL, bytes.NewReader(data[offset:offset+size]))
	if err != nil {
		e.t.Fatal(err)
	}
	for k, v := range p.Headers {
		if !strings.EqualFold(k, "Content-Length") { // a client sets it from the body
			req.Header.Set(k, v)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// downloads asks for the addresses of keys.
func (e *env) downloads(token string, keys []string, variants ...string) downloadsJSON {
	e.t.Helper()
	var out downloadsJSON
	if a := e.call("POST", "/v1/files/downloads", token, nil, map[string]any{"keys": keys, "variants": variants}, &out); a.status != http.StatusOK {
		e.t.Fatalf("downloads: %d %s", a.status, a.body)
	}
	return out
}

func fetch(t testing.TB, url string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, body
}

// stored reports whether the storage holds a file of app.
func (e *env) stored(app, key string) bool {
	e.t.Helper()
	_, err := e.s3.Head(context.Background(), app+"/"+key)
	if err != nil && !errors.Is(err, silo.ErrNotFound) {
		e.t.Fatal(err)
	}
	return err == nil
}

func eventually(t testing.TB, what string, ok func() bool) {
	t.Helper()
	// crate subscribes and publishes again within half a minute of an outage.
	deadline := time.Now().Add(45 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
