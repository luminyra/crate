//go:build integration

package e2e

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	adminv1 "github.com/luminyra/crate/api/gen/go/crate/admin/v1"
	"github.com/luminyra/crate/internal/adapter/storage/s3test"
	"github.com/luminyra/crate/internal/crate"
	cratesdk "github.com/luminyra/crate/sdk/go"
	"github.com/luminyra/hail"
	"github.com/luminyra/seal/safe"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

const (
	invalid  = "CRATE_INVALID_ARGUMENT"
	changed  = "CRATE_SETTINGS_CHANGED"
	appDown  = "CRATE_APP_UNUSABLE"
	internal = "CRATE_INTERNAL_ADDRESS"
)

// posts is an endpoint that keeps what is posted to it.
type posts struct {
	*httptest.Server
	mu     sync.Mutex
	bodies []string
}

func startPosts(t *testing.T) *posts {
	p := &posts{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		p.mu.Lock()
		defer p.mu.Unlock()
		p.bodies = append(p.bodies, string(b))
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *posts) has(text string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.ContainsFunc(p.bodies, func(b string) bool { return strings.Contains(b, text) })
}

// desk is the operators' API with one who may change settings and nothing else,
// and one who may only look.
type desk struct {
	*env
	adminv1.AdminServiceClient
	setter, viewer context.Context
	db             *sql.DB
}

func openDesk(t *testing.T, moved ...string) *desk {
	t.Helper()
	e := startWith(t, "[console]\napp = \""+consoleApp+"\"\n", moved...)
	db, err := sql.Open("pgx", e.database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	as := func(user, role string) context.Context {
		return metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+e.operator(user, role))
	}
	return &desk{e, adminv1.NewAdminServiceClient(e.dial()), as("sam", "crate.settings"), as("eve", "crate.viewer"), db}
}

// again is the operators' API of another crate that starts now.
func (d *desk) again() *desk {
	d.t.Helper()
	other := *d.env
	other.run()
	return &desk{&other, adminv1.NewAdminServiceClient(other.dial()), d.setter, d.viewer, d.db}
}

func must[T any](t testing.TB) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func reasonOf(err error) string {
	if err == nil {
		return ""
	}
	for _, d := range status.Convert(err).Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok {
			return info.GetReason()
		}
	}
	return err.Error()
}

func (d *desk) expect(what string, err error, want string) {
	d.t.Helper()
	if got := reasonOf(err); got != want {
		d.t.Errorf("%s: %q, want %q", what, got, want)
	}
}

// sql changes the database by hand, as crate never does, and has every replica
// read the settings again.
func (d *desk) sql(stmt string) {
	d.t.Helper()
	if _, err := d.db.ExecContext(d.t.Context(), stmt); err != nil {
		d.t.Fatal(err)
	}
	if _, err := d.db.ExecContext(d.t.Context(), "UPDATE settings_revision SET revision = revision + 1"); err != nil {
		d.t.Fatal(err)
	}
}

func (d *desk) count(query string, args ...any) int {
	d.t.Helper()
	var n int
	if err := d.db.QueryRowContext(d.t.Context(), query, args...).Scan(&n); err != nil {
		d.t.Fatal(err)
	}
	return n
}

func (d *desk) app(id string) *adminv1.AppSettings {
	d.t.Helper()
	return must[*adminv1.AppSettings](d.t)(d.GetApp(d.viewer, &adminv1.GetAppRequest{AppId: id}))
}

// update saves an app as it is, but for what change does.
func (d *desk) update(id string, change func(*adminv1.UpdateAppRequest)) (*adminv1.AppSettings, error) {
	d.t.Helper()
	now := d.app(id)
	r := &adminv1.UpdateAppRequest{AppId: id, Revision: now.GetRevision(), Enabled: now.GetApp().GetEnabled(), Purposes: now.GetApp().GetPurposes(), Limits: now.GetApp().GetLimits()}
	change(r)
	return d.UpdateApp(d.setter, r)
}

func (d *desk) purpose(r *adminv1.UpdateAppRequest, name string) *adminv1.Purpose {
	d.t.Helper()
	i := slices.IndexFunc(r.Purposes, func(p *adminv1.Purpose) bool { return p.GetName() == name })
	if i < 0 {
		d.t.Fatalf("no purpose %s", name)
	}
	return r.Purposes[i]
}

func (e *env) backend(key string) *cratesdk.Client {
	e.t.Helper()
	c, err := cratesdk.Dial(cratesdk.ClientConfig{Address: e.addrs["grpc"].String(), Key: key, Insecure: true})
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = c.Close() })
	return c
}

// reads fails the test unless who holds token gets the bytes of a file.
func (e *env) reads(what, token, key string, want []byte) {
	e.t.Helper()
	got := e.downloads(token, []string{key}).Downloads
	if len(got) != 1 {
		e.t.Errorf("%s: no address", what)
		return
	}
	if code, _, body := fetch(e.t, got[0].URL); code != http.StatusOK || !bytes.Equal(body, want) {
		e.t.Errorf("%s: %d, %d bytes", what, code, len(body))
	}
}

func (e *env) create(token, purpose, contentType string, size int) answer {
	e.t.Helper()
	return e.call("POST", "/v1/files/uploads", token, nil, map[string]any{"purpose": purpose, "contentType": contentType, "size": size}, nil)
}

// Who saves settings anew that cannot be read can neither leave out a purpose
// that has files nor open what was for the backend alone.
func TestRepairKeepsPurposes(t *testing.T) {
	d := openDesk(t)
	ada, bob := d.token("shop", unique("ada")), d.token("shop", unique("bob"))
	picture := pngOf(t, 8, 8)
	avatar := d.upload(ada, "avatar", "image/png", picture)
	contract := d.upload(ada, "contract", "application/pdf", []byte("%PDF-1.7"))
	was := d.app("shop")
	d.sql(`UPDATE apps SET settings = '"broken"' WHERE app_id = 'shop'`)
	x := d.again() // which has nothing from before.
	save := func(change func(*adminv1.UpdateAppRequest)) error {
		r := &adminv1.UpdateAppRequest{AppId: "shop", Revision: was.GetRevision(), Enabled: true, Limits: was.GetApp().GetLimits()}
		for _, p := range was.GetApp().GetPurposes() {
			r.Purposes = append(r.Purposes, proto.CloneOf(p))
		}
		change(r)
		_, err := x.UpdateApp(x.setter, r)
		return err
	}
	err := save(func(r *adminv1.UpdateAppRequest) { r.Purposes = nil })
	x.expect("forget every purpose", err, "CRATE_PURPOSE_IN_USE")
	if !strings.Contains(err.Error(), "avatar, contract") {
		t.Errorf("does not name what is missing: %v", err)
	}
	x.expect("forget one", save(func(r *adminv1.UpdateAppRequest) {
		r.Purposes = slices.DeleteFunc(r.Purposes, func(p *adminv1.Purpose) bool { return p.GetName() == "avatar" })
	}), "CRATE_PURPOSE_IN_USE")
	x.expect("open the contracts", save(func(r *adminv1.UpdateAppRequest) {
		d.purpose(r, "contract").Downloads = adminv1.Downloads_DOWNLOADS_APP
	}), "CRATE_PURPOSE_IN_USE")
	x.expect("save it as it was", save(func(*adminv1.UpdateAppRequest) {}), "")
	x.reads("the avatar", bob, avatar.Key, picture)
	if got := x.downloads(bob, []string{contract.Key}); len(got.Downloads) != 0 {
		t.Error("another user reads a contract")
	}
}

// crate does not start without a bucket that has files.
func TestBucketWithFilesMustBeListed(t *testing.T) {
	d := openDesk(t)
	must[*adminv1.AppSettings](t)(d.update("shop", func(r *adminv1.UpdateAppRequest) { d.purpose(r, "avatar").Bucket = s3test.Other }))
	raw, err := os.ReadFile(d.config)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "crate.toml")
	if err := os.WriteFile(path, bytes.Replace(raw, []byte(`"archive"`), nil, 1), 0o600); err != nil {
		t.Fatal(err)
	}
	other := *d.env
	other.config = path
	other.run() // the bucket has no file yet.
	d.upload(d.token("shop", unique("ada")), "avatar", "image/png", pngOf(t, 8, 8))
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := crate.Run(ctx, []string{"-config", path}, d.options()); err == nil || ctx.Err() != nil || !strings.Contains(err.Error(), "archive (1)") {
		t.Errorf("started without the bucket: %v", err)
	}
}

// Files that were uploaded stay readable whatever becomes of their purpose: its
// types, sizes, bucket and retention are for those that come, and a purpose that
// has files can only be closed.
func TestPurposeChanges(t *testing.T) {
	d := openDesk(t)
	ada, bob := d.token("shop", unique("ada")), d.token("shop", unique("bob"))
	picture, pdf := pngOf(t, 8, 8), []byte("%PDF-1.7")
	old := d.upload(ada, "avatar", "image/png", picture)
	contract := d.upload(ada, "contract", "application/pdf", pdf)
	var begun uploadJSON
	if a := d.call("POST", "/v1/files/uploads", ada, nil, map[string]any{"purpose": "avatar", "contentType": "image/png", "size": len(picture)}, &begun); a.status != http.StatusOK {
		t.Fatalf("%d %s", a.status, a.body)
	}

	must[*adminv1.AppSettings](t)(d.update("shop", func(r *adminv1.UpdateAppRequest) {
		p := d.purpose(r, "avatar")
		p.Types = []*adminv1.TypeLimit{{ContentType: "image/webp", MaxSize: 10}}
		p.Bucket, p.RetentionSeconds = s3test.Other, 3600
	}))
	if a := d.create(ada, "avatar", "image/png", 5); a.reason() != "CRATE_TYPE_NOT_ALLOWED" {
		t.Errorf("a type of before: %d %s", a.status, a.body)
	}
	if a := d.create(ada, "avatar", "image/webp", 11); a.reason() != "CRATE_TOO_LARGE" {
		t.Errorf("a size of before: %d %s", a.status, a.body)
	}
	d.reads("the old file of who uploaded it", ada, old.Key, picture)
	d.reads("the old file of another user", bob, old.Key, picture)
	// What was allowed before is completed where it began.
	for _, p := range begun.Parts {
		if code := d.send(p, picture); code != http.StatusOK {
			t.Fatalf("part: %d", code)
		}
	}
	if a := d.call("POST", "/v1/files/"+begun.File.Key+":complete", ada, nil, map[string]any{}, nil); a.status != http.StatusOK {
		t.Errorf("an upload from before: %d %s", a.status, a.body)
	}
	d.reads("the file that was begun before", ada, begun.File.Key, picture)
	// New ones go to the other bucket, and are read and removed there.
	fresh := d.upload(ada, "avatar", "image/webp", []byte("webp"))
	d.reads("a new file", bob, fresh.Key, []byte("webp"))
	bucketOf := func(key string) string {
		return must[*adminv1.FileDetail](t)(d.GetFile(d.viewer, &adminv1.GetFileRequest{AppId: "shop", Key: key})).GetBucket()
	}
	if a, b := bucketOf(old.Key), bucketOf(fresh.Key); a != s3test.Bucket || b != s3test.Other {
		t.Errorf("buckets %s and %s", a, b)
	}
	if d.stored("shop", fresh.Key) || !d.stored("shop", old.Key) {
		t.Error("a file is in the bucket of the other")
	}
	if old := must[*adminv1.FileDetail](t)(d.GetFile(d.viewer, &adminv1.GetFileRequest{AppId: "shop", Key: old.Key})); old.GetFile().GetExpireTime() != nil {
		t.Error("the new retention holds for an old file")
	}
	if fresh.ExpireTime == "" {
		t.Error("the new retention does not hold for a new file")
	}
	if err := d.shop.Delete(t.Context(), fresh.Key); err != nil {
		t.Fatal(err)
	}
	if err := d.shop.Delete(t.Context(), old.Key); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the old file to go from its bucket", func() bool { return !d.stored("shop", old.Key) })
	eventually(t, "the storage to be asked for the new one", func() bool {
		return d.count("SELECT count(*) FROM files WHERE key = $1 AND status <> 'deleted'", fresh.Key) == 0
	})

	// What only the backend could give out is not opened to the app.
	_, err := d.update("shop", func(r *adminv1.UpdateAppRequest) {
		d.purpose(r, "contract").Downloads = adminv1.Downloads_DOWNLOADS_APP
	})
	d.expect("open a purpose with files of the backend", err, "CRATE_PURPOSE_IN_USE")
	if !strings.Contains(err.Error(), "contract") || !strings.Contains(err.Error(), "Make another purpose") {
		t.Errorf("the refusal does not say what to do: %v", err)
	}
	if got := d.downloads(bob, []string{contract.Key}); len(got.Downloads) != 0 {
		t.Error("another user reads a contract")
	}

	// It has files: it cannot go or change its name, and can be closed.
	_, err = d.update("shop", func(r *adminv1.UpdateAppRequest) { r.Purposes = r.Purposes[:1] })
	d.expect("remove a purpose with files", err, "CRATE_PURPOSE_IN_USE")
	_, err = d.update("shop", func(r *adminv1.UpdateAppRequest) { d.purpose(r, "contract").Name = "deed" })
	d.expect("rename a purpose with files", err, "CRATE_PURPOSE_IN_USE")
	must[*adminv1.AppSettings](t)(d.update("shop", func(r *adminv1.UpdateAppRequest) { d.purpose(r, "contract").Closed = true }))
	if a := d.create(ada, "contract", "application/pdf", 5); a.reason() != "CRATE_PURPOSE_CLOSED" {
		t.Errorf("a closed purpose: %d %s", a.status, a.body)
	}
	d.reads("a file of a closed purpose", ada, contract.Key, pdf)
	// Without files, it opens, and goes.
	if err := d.shop.Delete(t.Context(), contract.Key); err != nil {
		t.Fatal(err)
	}
	must[*adminv1.AppSettings](t)(d.update("shop", func(r *adminv1.UpdateAppRequest) {
		d.purpose(r, "contract").Downloads = adminv1.Downloads_DOWNLOADS_APP
	}))
	must[*adminv1.AppSettings](t)(d.update("shop", func(r *adminv1.UpdateAppRequest) {
		r.Purposes = slices.DeleteFunc(r.Purposes, func(p *adminv1.Purpose) bool { return p.GetName() == "contract" })
	}))
	if a := d.create(ada, "contract", "application/pdf", 5); a.reason() != "CRATE_UNKNOWN_PURPOSE" {
		t.Errorf("a purpose that is gone: %d %s", a.status, a.body)
	}

	for name, change := range map[string]func(*adminv1.UpdateAppRequest){
		"a bucket that is not listed": func(r *adminv1.UpdateAppRequest) { r.Purposes[0].Bucket = "elsewhere" },
		"variants without imgproxy": func(r *adminv1.UpdateAppRequest) {
			r.Purposes[0].Variants = []*adminv1.Variant{{Name: "thumb", Resize: "fill", Width: 1, Height: 1, Format: "webp"}}
		},
		"SVG": func(r *adminv1.UpdateAppRequest) { r.Purposes[0].Types[0].ContentType = "image/svg+xml" },
		"a type twice": func(r *adminv1.UpdateAppRequest) {
			r.Purposes[0].Types = append(r.Purposes[0].Types, r.Purposes[0].Types[0])
		},
		"twice":         func(r *adminv1.UpdateAppRequest) { r.Purposes = append(r.Purposes, r.Purposes[0]) },
		"an uploader":   func(r *adminv1.UpdateAppRequest) { r.Purposes[0].Uploaders = []string{"anyone"} },
		"no downloads":  func(r *adminv1.UpdateAppRequest) { r.Purposes[0].Downloads = 0 },
		"no limits":     func(r *adminv1.UpdateAppRequest) { r.Limits = nil },
		"the retention": func(r *adminv1.UpdateAppRequest) { r.Purposes[0].RetentionSeconds = 1 << 60 },
		"many":          func(r *adminv1.UpdateAppRequest) { r.Purposes = slices.Repeat(r.Purposes, 51) },
	} {
		if name == "variants without imgproxy" && os.Getenv("CRATE_TEST_IMGPROXY_URL") != "" {
			continue
		}
		_, err := d.update("shop", change)
		d.expect(name, err, invalid)
	}
}

// An app of ward is added, called at once and on another replica, turned off and
// deleted, and no answer but one has its key.
func TestAppSettings(t *testing.T) {
	d := openDesk(t)
	for id, want := range map[string]string{"": invalid, "a/b": invalid, "nobody": invalid, consoleApp: invalid, "shop": "CRATE_APP_EXISTS"} {
		_, err := d.CreateApp(d.setter, &adminv1.CreateAppRequest{AppId: id})
		d.expect("add "+id, err, want)
	}
	d.ward.stop(true)
	_, err := d.CreateApp(d.setter, &adminv1.CreateAppRequest{AppId: "news"})
	d.expect("add while ward is down", err, "CRATE_WARD_UNAVAILABLE")
	d.ward.stop(false)
	news := must[*adminv1.AppSettings](t)(d.CreateApp(d.setter, &adminv1.CreateAppRequest{AppId: "news"}))
	if a := news.GetApp(); a.GetName() != "News" || a.GetIconUrl() != "https://ward.test/news/128.png" || !a.GetEnabled() || a.GetLimits().GetDailyUploads() != 300 {
		t.Errorf("added: %v", news)
	}
	key := must[*adminv1.CreateAppKeyResponse](t)(d.CreateAppKey(d.setter, &adminv1.CreateAppKeyRequest{AppId: "news", Name: "backend"}))
	if !strings.HasPrefix(key.GetSecret(), "crate_sk_") || key.GetKey().GetHint() != "••••"+key.GetSecret()[len(key.GetSecret())-4:] || key.GetKey().GetCreatedBy() != "sam" {
		t.Errorf("a new key: %v", key.GetKey())
	}
	_, err = d.CreateAppKey(d.setter, &adminv1.CreateAppKeyRequest{AppId: "news", Name: " "})
	d.expect("a key without a name", err, invalid)
	keys := must[*adminv1.ListAppKeysResponse](t)(d.ListAppKeys(d.viewer, &adminv1.ListAppKeysRequest{AppId: "news"}))
	if len(keys.GetKeys()) != 1 || strings.Contains(keys.String(), key.GetSecret()) ||
		d.count("SELECT count(*) FROM app_keys k, crate_audit a WHERE strpos(k::text || a::text, $1) > 0", key.GetSecret()) != 0 {
		t.Errorf("the key is shown or stored: %v", keys)
	}

	// The next request of any replica follows.
	saved := must[*adminv1.AppSettings](t)(d.update("news", func(r *adminv1.UpdateAppRequest) {
		r.Purposes = []*adminv1.Purpose{{Name: "scan", Uploaders: []string{"users"}, Downloads: adminv1.Downloads_DOWNLOADS_BACKEND, Types: []*adminv1.TypeLimit{{ContentType: "image/png", MaxSize: 100}}}}
		r.Limits.DailyUploads = 1
	}))
	other := d.again()
	usage := func(c *cratesdk.Client) string {
		_, _, err := c.Usage(t.Context(), "")
		return reasonOf(err)
	}
	here, there := d.backend(key.GetSecret()), other.backend(key.GetSecret())
	if a, b := usage(here), usage(there); a != "" || b != "" {
		t.Errorf("with the new key: %q, %q", a, b)
	}
	ann := d.token("news", unique("ann"))
	if a, b := d.create(ann, "scan", "image/png", 5), d.create(ann, "scan", "image/png", 5); a.status != http.StatusOK || b.reason() != "CRATE_DAILY_LIMIT" {
		t.Errorf("under the new limit: %s, %s", a.body, b.body)
	}
	_, err = d.UpdateApp(d.setter, &adminv1.UpdateAppRequest{AppId: "news", Revision: news.GetRevision(), Enabled: true})
	d.expect("an earlier revision", err, changed)
	if again := must[*adminv1.AppSettings](t)(d.update("news", func(*adminv1.UpdateAppRequest) {})); again.GetRevision() != saved.GetRevision() {
		t.Error("saving the same made a change")
	}

	must[*adminv1.RevokeAppKeyResponse](t)(d.RevokeAppKey(d.setter, &adminv1.RevokeAppKeyRequest{AppId: "news", KeyId: key.GetKey().GetKeyId()}))
	_, err = d.RevokeAppKey(d.setter, &adminv1.RevokeAppKeyRequest{AppId: "news", KeyId: key.GetKey().GetKeyId()})
	d.expect("revoke again", err, "CRATE_UNKNOWN_KEY")
	if got := usage(here); got != "CRATE_UNAUTHENTICATED" {
		t.Errorf("a revoked key: %s", got)
	}
	eventually(t, "the revoked key to be refused by the other replica", func() bool { return usage(there) == "CRATE_UNAUTHENTICATED" })

	for _, bad := range []string{"nope", "sk_shop"} {
		_, err = d.SetWardKey(d.setter, &adminv1.SetWardKeyRequest{AppId: "news", Key: bad})
		d.expect("the ward key "+bad, err, invalid)
	}
	if a := must[*adminv1.AppSettings](t)(d.SetWardKey(d.setter, &adminv1.SetWardKeyRequest{AppId: "news", Key: "sk_news"})); a.GetWardKeyHint() != "••••" || a.GetWardKeyProblem() != "" {
		t.Errorf("the ward key: %v", a)
	}

	// Turned off, nobody of it gets in, and ward's deletions still hold.
	adas := unique("ada")
	f := d.upload(d.token("shop", adas), "avatar", "image/png", pngOf(t, 2, 2))
	must[*adminv1.AppSettings](t)(d.update("shop", func(r *adminv1.UpdateAppRequest) { r.Enabled = false }))
	if got := usage(d.shop); got != "CRATE_UNKNOWN_APP" {
		t.Errorf("the backend of an app that is off: %s", got)
	}
	if a := d.create(d.token("shop", adas), "avatar", "image/png", 5); a.status != http.StatusForbidden || a.reason() != "CRATE_UNKNOWN_APP" {
		t.Errorf("a user of an app that is off: %d %s", a.status, a.body)
	}
	d.wardDeletes("user.deleted", "shop", adas)
	eventually(t, "the file of a deleted user of an app that is off to go", func() bool { return !d.stored("shop", f.Key) })

	_, err = d.DeleteApp(d.setter, &adminv1.DeleteAppRequest{AppId: "news"})
	d.expect("delete an app that was used", err, "CRATE_APP_IN_USE")
	before := d.app("blog")
	must[*adminv1.DeleteAppResponse](t)(d.DeleteApp(d.setter, &adminv1.DeleteAppRequest{AppId: "blog"}))
	_, err = d.GetApp(d.viewer, &adminv1.GetAppRequest{AppId: "blog"})
	d.expect("a deleted app", err, "CRATE_UNKNOWN_APP")
	if after := must[*adminv1.AppSettings](t)(d.CreateApp(d.setter, &adminv1.CreateAppRequest{AppId: "blog"})); after.GetRevision() <= before.GetRevision() {
		t.Error("an app that was added again goes back in revisions")
	}
	if n := d.count("SELECT count(*) FROM crate_audit WHERE action = 'app.update' AND actor_id = 'sam' AND attrs->>'fields' = 'purposes.scan, limits'"); n != 1 {
		t.Errorf("%d records name what was changed", n)
	}
}

// The webhook of an app moves, is turned off and deleted while crate runs, and
// its secrets are never shown.
func TestWebhookSettings(t *testing.T) {
	d := openDesk(t)
	hook := func() *adminv1.WebhookSettings {
		t.Helper()
		return must[*adminv1.WebhookSettings](t)(d.GetWebhook(d.viewer, &adminv1.GetWebhookRequest{AppId: "shop"}))
	}
	was := hook()
	if !was.GetEnabled() || !strings.HasPrefix(was.GetSecretHints()["url"], "http://127.0.0.1:") || len(was.GetSecretHints()) != 2 {
		t.Errorf("imported: %v", was)
	}
	there, secret, keep := startPosts(t), hail.NewSecret().Encode(), []string{"url", "secret"}
	save := func(c *adminv1.SaveWebhookRequest) (*adminv1.WebhookSettings, error) {
		c.AppId = "shop"
		if c.Revision == 0 {
			c.Revision = hook().GetRevision()
		}
		return d.SaveWebhook(d.setter, c)
	}
	for name, c := range map[string]struct {
		change *adminv1.SaveWebhookRequest
		want   string
	}{
		"an internal address":  {&adminv1.SaveWebhookRequest{Secrets: map[string]string{"url": "http://169.254.169.254/latest", "secret": secret}}, internal},
		"an odd one":           {&adminv1.SaveWebhookRequest{Secrets: map[string]string{"url": "http://10.1/", "secret": secret}}, internal},
		"no address":           {&adminv1.SaveWebhookRequest{Secrets: map[string]string{"url": "shop", "secret": secret}}, invalid},
		"no secret":            {&adminv1.SaveWebhookRequest{Secrets: map[string]string{"url": there.URL}}, invalid},
		"an unknown event":     {&adminv1.SaveWebhookRequest{Settings: map[string]string{"events": "post.created"}, KeepSecrets: keep}, invalid},
		"a secret in the open": {&adminv1.SaveWebhookRequest{Settings: map[string]string{"url": there.URL}, KeepSecrets: keep[1:]}, invalid},
	} {
		_, err := save(c.change)
		d.expect(name, err, c.want)
	}
	moved := must[*adminv1.WebhookSettings](t)(save(&adminv1.SaveWebhookRequest{Enabled: true, Secrets: map[string]string{"url": there.URL + "/a-path-of-ours", "secret": secret}, Settings: map[string]string{"events": "file.completed"}}))
	if strings.Contains(moved.String(), "a-path") || moved.GetProblem() != "" {
		t.Errorf("saved: %v", moved)
	}
	_, err := save(&adminv1.SaveWebhookRequest{Revision: was.GetRevision(), KeepSecrets: keep})
	d.expect("an earlier revision", err, changed)
	ada := d.token("shop", unique("ada"))
	f := d.upload(ada, "avatar", "image/png", pngOf(t, 2, 2))
	eventually(t, "the new endpoint", func() bool { return there.has(f.Key) })

	must[*adminv1.WebhookSettings](t)(save(&adminv1.SaveWebhookRequest{KeepSecrets: keep}))
	unsent := d.upload(ada, "avatar", "image/png", pngOf(t, 2, 2))
	on := must[*adminv1.WebhookSettings](t)(save(&adminv1.SaveWebhookRequest{Enabled: true, KeepSecrets: keep}))
	f = d.upload(ada, "avatar", "image/png", pngOf(t, 2, 2))
	eventually(t, "the endpoint that is on again", func() bool { return there.has(f.Key) })
	if there.has(unsent.Key) {
		t.Error("an event of when it was off was sent")
	}
	must[*adminv1.DeleteWebhookResponse](t)(d.DeleteWebhook(d.setter, &adminv1.DeleteWebhookRequest{AppId: "shop"}))
	_, err = d.DeleteWebhook(d.setter, &adminv1.DeleteWebhookRequest{AppId: "shop"})
	d.expect("delete it again", err, "CRATE_NO_WEBHOOK")
	again := must[*adminv1.WebhookSettings](t)(d.SaveWebhook(d.setter, &adminv1.SaveWebhookRequest{AppId: "shop", Secrets: map[string]string{"url": there.URL, "secret": secret}}))
	if again.GetRevision() <= on.GetRevision() {
		t.Error("a webhook that was set up again goes back in revisions")
	}

	// What is sealed opens beside no other settings, in no other row and at no
	// other revision.
	for name, stmt := range map[string]string{
		"other settings":    `UPDATE app_webhooks SET settings = '{"events": "file.*"}' WHERE app_id = 'shop'`,
		"another revision":  `UPDATE app_webhooks SET revision = revision + 1000000 WHERE app_id = 'shop'`,
		"another app's row": `WITH gone AS (DELETE FROM app_webhooks WHERE app_id = 'shop' RETURNING *) INSERT INTO app_webhooks SELECT 'blog', enabled, settings, secrets, hints, revision, updated_at FROM gone`,
	} {
		must[*adminv1.WebhookSettings](t)(save(&adminv1.SaveWebhookRequest{Enabled: true, Secrets: map[string]string{"url": there.URL, "secret": secret}}))
		d.sql(stmt)
		app := "shop"
		if name == "another app's row" {
			app = "blog"
		}
		if w := must[*adminv1.WebhookSettings](t)(d.GetWebhook(d.viewer, &adminv1.GetWebhookRequest{AppId: app})); !strings.Contains(w.GetProblem(), "cannot be opened") {
			t.Errorf("%s: %q", name, w.GetProblem())
		}
	}
}

// What cannot be used of one app holds nothing else back: it goes on as before,
// or alone stands still when there is no before, and a save repairs it.
func TestBrokenSettings(t *testing.T) {
	d := openDesk(t)
	ada := d.token("shop", unique("ada"))
	f := d.upload(ada, "avatar", "image/png", pngOf(t, 2, 2))
	d.sql(`UPDATE apps SET settings = '{"purposes": 5}' WHERE app_id = 'shop'`)
	d.sql(`UPDATE app_webhooks SET settings = '["x"]' WHERE app_id = 'shop'`)
	apps := func(d *desk) map[string]*adminv1.App {
		out := map[string]*adminv1.App{}
		for _, a := range must[*adminv1.ListAppsResponse](t)(d.ListApps(d.viewer, &adminv1.ListAppsRequest{})).GetApps() {
			out[a.GetAppId()] = a
		}
		return out
	}
	eventually(t, "the problem to show", func() bool { return apps(d)["shop"].GetProblem() != "" })
	if a := apps(d); a["shop"].GetStopped() || len(a["shop"].GetPurposes()) != 2 || a["blog"].GetProblem() != "" {
		t.Errorf("apps: %v", a)
	}
	g := d.upload(ada, "avatar", "image/png", pngOf(t, 2, 2))
	d.hook.wait(t, "completed shop "+g.Key)
	// Another app changes meanwhile, and at once.
	must[*adminv1.AppSettings](t)(d.update("blog", func(r *adminv1.UpdateAppRequest) { r.Enabled = false }))
	if _, _, err := d.blog.Usage(t.Context(), ""); reasonOf(err) != "CRATE_UNKNOWN_APP" {
		t.Errorf("the other app after it was turned off: %v", err)
	}

	// A crate that starts now has nothing from before. It deletes no file of
	// which it does not know whether it stays.
	fresh := d.again()
	if a := fresh.create(ada, "avatar", "image/png", 5); a.reason() != appDown {
		t.Errorf("an app without usable settings: %d %s", a.status, a.body)
	}
	if a := apps(fresh); !a["shop"].GetStopped() || a["blog"].GetStopped() {
		t.Errorf("a crate that starts: %v", a)
	}
	must[*adminv1.Overview](t)(fresh.GetOverview(d.viewer, &adminv1.GetOverviewRequest{}))
	_, err := fresh.SetWardKey(d.setter, &adminv1.SetWardKeyRequest{AppId: "shop", Key: "sk_shop"})
	d.expect("a change beside settings that cannot be read", err, invalid)
	must[*adminv1.AppSettings](t)(fresh.update("shop", func(r *adminv1.UpdateAppRequest) {
		r.Limits = &adminv1.Limits{DailyUploads: 10, DailyBytes: 1000}
		r.Purposes = []*adminv1.Purpose{{Name: "avatar", Uploaders: []string{"users"}, Downloads: adminv1.Downloads_DOWNLOADS_APP, Types: []*adminv1.TypeLimit{{ContentType: "image/png", MaxSize: 100}}}}
	}))
	fresh.reads("a file of before the repair", ada, f.Key, pngOf(t, 2, 2))
	eventually(t, "the repair on the first replica", func() bool { return apps(d)["shop"].GetProblem() == "" })
}

// Of those who save at the same time, one does, and the others are told.
func TestSettingsAtOnce(t *testing.T) {
	d := openDesk(t)
	now := d.app("shop")
	var saved, refused atomic.Int32
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			_, err := d.UpdateApp(d.setter, &adminv1.UpdateAppRequest{AppId: "shop", Revision: now.GetRevision(), Enabled: true, Purposes: now.GetApp().GetPurposes(), Limits: &adminv1.Limits{DailyUploads: int64(i + 1), DailyBytes: 1}})
			switch reasonOf(err) {
			case "":
				saved.Add(1)
			case changed:
				refused.Add(1)
			default:
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if saved.Load() != 1 || refused.Load() != 7 {
		t.Errorf("%d saved, %d refused", saved.Load(), refused.Load())
	}
}

// A new key of [secrets] seals everything again at the start, and with the wrong
// one crate starts and says so.
func TestRotateSecrets(t *testing.T) {
	d := openDesk(t, "[ward.secret_keys]\nshop = \"sk_shop\"\n")
	raw, err := os.ReadFile(d.config)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(raw), "key = \"")
	old, rest, _ := strings.Cut(rest, "\"")
	restart := func(secrets string) string {
		t.Helper()
		d.config = filepath.Join(t.TempDir(), "crate.toml")
		if err := os.WriteFile(d.config, []byte("[secrets]\n"+secrets+rest), 0o600); err != nil {
			t.Fatal(err)
		}
		x := d.again()
		return must[*adminv1.WebhookSettings](t)(x.GetWebhook(d.viewer, &adminv1.GetWebhookRequest{AppId: "shop"})).GetProblem() + x.app("shop").GetWardKeyProblem()
	}
	next := safe.GenerateKey()
	if got := restart(fmt.Sprintf("key = %q\nkey_id = \"2\"\nprevious = { \"1\" = %q }", next, old)); got != "" {
		t.Errorf("sealed again: %q", got)
	}
	if n := d.count("SELECT count(*) FROM app_webhooks w JOIN apps a USING (app_id) WHERE app_id = 'shop' AND secrets LIKE 'cenc1:2:%' AND ward_key LIKE 'cenc1:2:%'"); n != 1 {
		t.Error("not everything is sealed with the new key")
	}
	if got := restart(fmt.Sprintf("key = %q\nkey_id = \"2\"", next)); got != "" {
		t.Errorf("without the old key: %q", got)
	}
	if got := restart(fmt.Sprintf("key = %q\nkey_id = \"3\"", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 32))))); strings.Count(got, "cannot be opened") != 2 {
		t.Errorf("with another key: %q", got)
	}
}

// crate import says what it would do and does it once, all or nothing.
func TestImport(t *testing.T) {
	d := openDesk(t)
	dir := t.TempDir()
	vars := map[string]string{} // of the environment.
	run := func(text string, args ...string) (string, error) {
		t.Helper()
		old := filepath.Join(dir, "old.toml")
		if err := os.WriteFile(old, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		// A collector that is away holds no command back.
		o := d.options()
		o.Lookup = func(name string) (string, bool) {
			if value, ok := vars[name]; ok {
				return value, ok
			}
			value, ok := map[string]string{"CRATE_TELEMETRY_OTLP_ENDPOINT": "127.0.0.1:1", "CRATE_TELEMETRY_OTLP_INSECURE": "true"}[name]
			return value, ok
		}
		var out strings.Builder
		err := crate.Import(context.Background(), append([]string{old, "-config", d.config}, args...), o, &out)
		return out.String(), err
	}
	const key = "crate_sk_ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	app := func(more, purpose string) string {
		return "[[apps]]\nid = \"news\"\nkeys = [\"" + key + "\"]\nlimits = { daily_uploads = 10, daily_bytes = 1000 }\n" + more +
			"\n[[apps.purposes]]\nname = \"scan\"\nuploaders = [\"users\"]\ndownloads = \"app\"\ntypes = { \"image/png\" = 100 }\n" + purpose + "\n"
	}
	for _, args := range [][]string{nil, {"-yes"}} {
		if _, err := run(app("", ""), args...); err == nil || !strings.Contains(err.Error(), "has apps already") {
			t.Errorf("a second import, %v: %v", args, err)
		}
	}
	if _, err := d.db.ExecContext(t.Context(), "DELETE FROM apps"); err != nil {
		t.Fatal(err)
	}
	secret := hail.NewSecret().Encode()
	for name, text := range map[string]string{
		"no apps": "", "a slash": strings.Replace(app("", ""), "news", "a/b", 1), "twice": app("", "") + strings.Replace(app("", ""), key, key+"x", 1),
		"a short key": strings.Replace(app("", ""), key, "crate_sk_short", 1), "a key twice": app("", "") + strings.Replace(app("", ""), "news", "blog", 1),
		"no limits": strings.Replace(app("", ""), "daily_bytes = 1000", "daily_bytes = 0", 1), "an uploader": strings.Replace(app("", ""), `["users"]`, `["anyone"]`, 1),
		"SVG": strings.Replace(app("", ""), "image/png", "image/svg+xml", 1), "deleted uploaders": app("", `on_uploader_deleted = "anonymize"`), "an unknown setting": app("x = 1", ""),
		"a bad webhook": app(`webhook = { enabled = true, url = "ftp://x", secrets = ["`+secret+`"] }`, ""),
		"three secrets": app(`webhook = { enabled = true, url = "https://x.test", secrets = ["`+secret+`", "`+secret+`", "`+secret+`"] }`, ""),
		"a ward key":    app("", "") + "[ward.secret_keys]\nnews = \"nope\"\n", "a ward key of no app": app("", "") + "[ward.secret_keys]\nother = \"sk_1\"\n",
		"the console": strings.Replace(app("", ""), "news", consoleApp, 1),
	} {
		if out, err := run(text, "-yes"); err == nil {
			t.Errorf("%s: imported\n%s", name, out)
		} else if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), key) {
			t.Errorf("%s: shows a secret", name)
		}
	}
	good := "[webhooks]\nallow_private_networks = true\n" + app(`name = "The news"
webhook = { url = "nowhere" }`, `retention = "720h"
on_uploader_deleted = "keep"`) + "[ward.secret_keys]\nnews = \"sk_news\"\n"
	out, err := run(good)
	for _, want := range []string{`"The news" is left out`, "purposes   scan", "10 uploads and 1000 bytes", "was not enabled", "allow_networks", "ward key   yes", "nothing was written"} {
		if err != nil || !strings.Contains(out, want) {
			t.Errorf("looking: %v, no %q in\n%s", err, want, out)
		}
	}
	if n := d.count("SELECT count(*) FROM apps"); n != 0 || strings.Contains(out, key) || strings.Contains(out, "sk_news") {
		t.Errorf("%d apps before the import, or it shows a key", n)
	}
	// The file may refer to the environment, which crate replaced too.
	hidden := strings.Replace(good, key, "${BACKEND_KEY}", 1)
	if _, err := run(hidden, "-yes"); err == nil || !strings.Contains(err.Error(), "BACKEND_KEY") {
		t.Errorf("a reference to nothing: %v", err)
	}
	vars["BACKEND_KEY"], vars["CRATE_WEBHOOKS_ALLOW_PRIVATE_NETWORKS"] = key, "perhaps"
	if _, err := run(hidden); err == nil || !strings.Contains(err.Error(), "CRATE_WEBHOOKS_ALLOW_PRIVATE_NETWORKS") || strings.Contains(err.Error(), "perhaps") {
		t.Errorf("a variable that cannot be read: %v", err)
	}
	vars["CRATE_WEBHOOKS_ALLOW_PRIVATE_NETWORKS"] = "true"
	if out, err := run(strings.Replace(hidden, "allow_private_networks = true", "", 1)); err != nil || !strings.Contains(out, "keys       1") || !strings.Contains(out, "allow_networks") {
		t.Errorf("with variables: %v\n%s", err, out)
	}
	if out, err = run(good, "-yes"); err != nil || !strings.Contains(out, "imported 1 apps") {
		t.Fatalf("%v\n%s", err, out)
	}
	x := d.again()
	if p := x.app("news").GetApp().GetPurposes(); len(p) != 1 || p[0].GetRetentionSeconds() != 720*3600 || !p[0].GetKeepDeleted() || !slices.Equal(p[0].GetUploaders(), []string{"users"}) {
		t.Errorf("imported: %v", p)
	}
	if _, _, err := x.backend(key).Usage(t.Context(), ""); err != nil {
		t.Errorf("the key from before: %v", err)
	}
}
