package crate_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	cratev1 "github.com/luminyra/crate/api/gen/go/crate/v1"
	"github.com/luminyra/crate/event"
	crate "github.com/luminyra/crate/sdk/go"
	"github.com/luminyra/disc"
	"github.com/luminyra/dove"
	"github.com/luminyra/hail"
	"github.com/luminyra/resil"
	"github.com/luminyra/trans/rpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// fake is a crate and its storage. A file of more than partSize bytes is sent
// in parts.
type fake struct {
	cratev1.UnimplementedBackendServiceServer
	storage string

	mu        sync.Mutex
	partSize  int64
	size      int64
	ttl       time.Duration // of the first addresses
	parts     map[int][]byte
	auth      []string
	deleted   []string
	completed bool
	asked     [][]int32
	answers   []int // of the next requests to the storage, before it takes any
	requests  int
}

func (f *fake) seen(ctx context.Context) {
	md, _ := metadata.FromIncomingContext(ctx)
	f.auth = append(f.auth, strings.Join(md.Get("authorization"), "|"))
}

func (f *fake) count() int32 { return int32((f.size + f.partSize - 1) / f.partSize) } //nolint:gosec // Small.

func (f *fake) address(n int32, ttl time.Duration) *cratev1.PartAddress {
	offset := int64(n-1) * f.partSize
	return &cratev1.PartAddress{
		Number: n, Offset: offset, Size: min(f.partSize, f.size-offset), Method: http.MethodPut, Url: fmt.Sprintf("%s/%d?signature=topsecret", f.storage, n),
		Headers: map[string]string{"X-Part": strconv.Itoa(int(n))}, ExpireTime: timestamppb.New(time.Now().Add(ttl)),
	}
}

func (f *fake) CreateUpload(ctx context.Context, r *cratev1.BackendServiceCreateUploadRequest) (*cratev1.CreateUploadResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen(ctx)
	if r.GetPurpose() == "none" {
		return nil, status.Error(codes.InvalidArgument, "no such purpose")
	}
	f.size, f.parts = r.GetSize(), map[int][]byte{}
	resp := &cratev1.CreateUploadResponse{File: &cratev1.File{Key: r.GetUploader() + "/K", Name: r.GetName()}, PartCount: f.count(), PartSize: min(f.partSize, f.size)}
	for n := int32(1); n <= min(f.count(), 2); n++ {
		resp.Parts = append(resp.Parts, f.address(n, f.ttl))
	}
	return resp, nil
}

func (f *fake) GetPartAddresses(_ context.Context, r *cratev1.GetPartAddressesRequest) (*cratev1.GetPartAddressesResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, r.GetNumbers())
	resp := &cratev1.GetPartAddressesResponse{}
	for _, n := range r.GetNumbers() {
		resp.Parts = append(resp.Parts, f.address(n, time.Hour))
	}
	return resp, nil
}

func (f *fake) CompleteUpload(_ context.Context, r *cratev1.CompleteUploadRequest) (*cratev1.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.completed = true
	return &cratev1.File{Key: r.GetKey(), Status: cratev1.FileStatus_FILE_STATUS_READY}, nil
}

func (f *fake) DeleteFile(_ context.Context, r *cratev1.DeleteFileRequest) (*cratev1.DeleteFileResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, r.GetKey())
	return &cratev1.DeleteFileResponse{}, nil
}

func (f *fake) GetFile(_ context.Context, r *cratev1.GetFileRequest) (*cratev1.File, error) {
	return &cratev1.File{Key: r.GetKey()}, nil
}

func (f *fake) GetUsage(_ context.Context, r *cratev1.GetUsageRequest) (*cratev1.Usage, error) {
	return &cratev1.Usage{Files: int64(len(r.GetUploader())), Bytes: 7}, nil
}

func (f *fake) GetDownloadURLs(_ context.Context, r *cratev1.GetDownloadURLsRequest) (*cratev1.GetDownloadURLsResponse, error) {
	if slices.Contains(r.GetKeys(), "u/away") {
		return &cratev1.GetDownloadURLsResponse{UnavailableKeys: []string{"u/away"}}, nil
	}
	resp := &cratev1.GetDownloadURLsResponse{}
	for _, k := range r.GetKeys() {
		if k != "u/none" {
			resp.Downloads = append(resp.Downloads, &cratev1.Download{Url: "https://s3/" + k, VariantUrls: map[string]string{strings.Join(r.GetVariants(), "+"): "v"}})
		}
	}
	return resp, nil
}

func (f *fake) ListFiles(_ context.Context, r *cratev1.BackendServiceListFilesRequest) (*cratev1.ListFilesResponse, error) {
	switch r.GetPageToken() {
	case "":
		return &cratev1.ListFilesResponse{Files: []*cratev1.File{{Key: r.GetUploader() + "/1"}, {Key: r.GetPurpose() + "/2"}}, NextPageToken: "next"}, nil
	case "next":
		if r.GetUploader() == "broken" {
			return nil, status.Error(codes.Unavailable, "away")
		}
		return &cratev1.ListFilesResponse{Files: []*cratev1.File{{Key: "u/3"}}}, nil
	}
	return nil, status.Error(codes.InvalidArgument, "token")
}

// ServeHTTP is the storage.
func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests++
	answer := http.StatusOK
	if len(f.answers) > 0 {
		answer, f.answers = f.answers[0], f.answers[1:]
	}
	f.mu.Unlock()
	if answer != http.StatusOK {
		w.WriteHeader(answer) // before the body was read
		return
	}
	body, err := io.ReadAll(r.Body)
	n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/"))
	if err != nil || r.Header.Get("X-Part") != strconv.Itoa(n) || r.ContentLength != int64(len(body)) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.parts[n] = body
}

// stored returns what the storage was sent, the parts put together.
func (f *fake) stored() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []byte
	for n := 1; n <= len(f.parts); n++ {
		out = append(out, f.parts[n]...)
	}
	return out
}

func start(t *testing.T) (*fake, *crate.Client) {
	t.Helper()
	f := &fake{partSize: 1 << 20, ttl: time.Hour}
	storage := httptest.NewServer(f)
	t.Cleanup(storage.Close)
	f.storage = storage.URL
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	cratev1.RegisterBackendServiceServer(server, f)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	client, err := crate.Dial(crate.ClientConfig{Address: listener.Addr().String(), Key: "crate_sk_shop", Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return f, client
}

func TestUpload(t *testing.T) {
	small, large := bytes.Repeat([]byte("abc"), 1000), bytes.Repeat([]byte("0123456"), 700_000) // 4.9 MB, in 5 parts
	stream := func(b []byte) io.Reader { return io.MultiReader(bytes.NewReader(b)) }
	for name, c := range map[string]struct {
		data    []byte
		reader  func([]byte) io.Reader
		size    bool // announced
		answers []int
		ttl     time.Duration
	}{
		"small, from a file":       {data: small},
		"small, a stream":          {data: small, reader: stream, size: true},
		"small, failing at first":  {data: small, answers: []int{503, 500}},
		"large, a stream":          {data: large, reader: stream, size: true},
		"large, a slow stream":     {data: large, reader: func(b []byte) io.Reader { return iotest.HalfReader(bytes.NewReader(b)) }, size: true},
		"large, failing at first":  {data: large, answers: []int{200, 503, 429, 200, 408}},
		"large, addresses expired": {data: large, ttl: time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			f, client := start(t)
			f.answers = c.answers
			if c.ttl > 0 {
				f.ttl = c.ttl
			}
			u := crate.Upload{Uploader: "u", Purpose: "p", ContentType: "text/plain", Name: "n"}
			if c.size {
				u.Size = int64(len(c.data))
			}
			var r io.Reader = bytes.NewReader(c.data)
			if c.reader != nil {
				r = c.reader(c.data)
			}
			got, err := client.Upload(t.Context(), u, r)
			if err != nil || got.GetKey() != "u/K" || !f.completed || len(f.deleted) != 0 {
				t.Fatal(got, err, f.deleted)
			}
			if !bytes.Equal(f.stored(), c.data) {
				t.Errorf("%d bytes arrived of %d", len(f.stored()), len(c.data))
			}
			if c.ttl > 0 && (len(f.asked) == 0 || f.asked[0][0] != 1) {
				t.Errorf("asked for %v", f.asked)
			}
			if f.auth[0] != "Bearer crate_sk_shop" {
				t.Error(f.auth)
			}
		})
	}
	// A reader that is part of the way through is uploaded from there.
	f, client := start(t)
	r := bytes.NewReader([]byte("skipped, sent"))
	if _, err := r.Seek(9, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Upload(t.Context(), crate.Upload{Uploader: "u", Purpose: "p"}, r); err != nil || string(f.stored()) != "sent" {
		t.Errorf("%q, %v", f.stored(), err)
	}
}

// An upload that fails deletes what it began, and its error does not tell the
// address.
func TestUploadFails(t *testing.T) {
	large := make([]byte, 3<<20)
	broken := errors.New("broken")
	for name, c := range map[string]struct {
		upload   crate.Upload
		reader   io.Reader
		answers  []int
		want     string
		requests int
	}{
		"refused":         {crate.Upload{Size: 3}, strings.NewReader("abc"), []int{403}, "answered 403", 1},
		"away":            {crate.Upload{Size: 3}, strings.NewReader("abc"), []int{503, 503, 503, 503, 503}, "answered 503", 4},
		"a stream, away":  {crate.Upload{Size: 3}, io.MultiReader(strings.NewReader("abc")), []int{503}, "answered 503", 1},
		"too short":       {crate.Upload{Size: 2 << 20}, io.LimitReader(bytes.NewReader(large), 5), nil, "unexpected EOF", 0},
		"too long":        {crate.Upload{Size: 2 << 20}, io.MultiReader(bytes.NewReader(large)), nil, "longer than its Size", 2},
		"a broken reader": {crate.Upload{Size: 2 << 20}, iotest.ErrReader(broken), nil, "broken", 0},
	} {
		t.Run(name, func(t *testing.T) {
			f, client := start(t)
			f.answers = c.answers
			c.upload.Uploader, c.upload.Purpose = "u", "p"
			_, err := client.Upload(t.Context(), c.upload, c.reader)
			if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "topsecret") {
				t.Errorf("%v, want %q", err, c.want)
			}
			if f.completed || len(f.deleted) != 1 || f.deleted[0] != "u/K" || f.requests != c.requests {
				t.Errorf("completed %v, deleted %v, %d requests", f.completed, f.deleted, f.requests)
			}
		})
	}
	f, client := start(t)
	for name, c := range map[string]struct {
		upload crate.Upload
		reader io.Reader
	}{"no size": {crate.Upload{}, io.MultiReader(strings.NewReader("abc"))}, "empty": {crate.Upload{}, strings.NewReader("")}, "refused by crate": {crate.Upload{Purpose: "none"}, strings.NewReader("abc")}} {
		if _, err := client.Upload(t.Context(), c.upload, c.reader); err == nil {
			t.Errorf("%s passes", name)
		}
	}
	if len(f.deleted) != 0 {
		t.Errorf("deleted %v", f.deleted)
	}
	// The storage cannot be reached, and the caller gives up: what was begun is
	// still deleted.
	f.storage = "http://127.0.0.1:1"
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, err := client.Upload(ctx, crate.Upload{Uploader: "u"}, strings.NewReader("abc")); err == nil || strings.Contains(err.Error(), "topsecret") {
		t.Error(err)
	}
	if len(f.deleted) != 1 {
		t.Errorf("deleted %v", f.deleted)
	}
}

func TestClient(t *testing.T) {
	for _, cfg := range []crate.ClientConfig{{Key: "crate_sk_x"}, {Address: "a:1", Key: "sk_x"}} {
		if _, err := crate.Dial(cfg); err == nil {
			t.Errorf("Dial(%+v) passed", cfg)
		}
	}
	_, client := start(t)
	ctx := t.Context()
	if f, err := client.File(ctx, "u/K"); err != nil || f.GetKey() != "u/K" {
		t.Error(f, err)
	}
	if n, size, err := client.Usage(ctx, "abc"); err != nil || n != 3 || size != 7 {
		t.Error(n, size, err)
	}
	if d, err := client.DownloadURL(ctx, "u/K", "thumb"); err != nil || d.GetUrl() != "https://s3/u/K" || d.GetVariantUrls()["thumb"] != "v" {
		t.Error(d, err)
	}
	if _, err := client.DownloadURL(ctx, "u/none"); !errors.Is(err, crate.ErrNoFile) {
		t.Error(err)
	}
	if _, err := client.DownloadURL(ctx, "u/away"); !errors.Is(err, crate.ErrUnavailable) {
		t.Error(err)
	}
	if err := client.Delete(ctx, "u/K"); err != nil {
		t.Error(err)
	}
	var got []string
	for f, err := range client.List(ctx, crate.ListOptions{Uploader: "u", Purpose: "p"}) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, f.GetKey())
	}
	if strings.Join(got, " ") != "u/1 p/2 u/3" {
		t.Error(got)
	}
	for _, err := range client.List(ctx, crate.ListOptions{}) {
		if err != nil {
			t.Error(err)
		}
		break
	}
	var last error
	n := 0
	for _, err := range client.List(ctx, crate.ListOptions{Uploader: "broken"}) {
		n, last = n+1, err
	}
	if n != 3 || status.Code(last) != codes.Unavailable {
		t.Error(n, last)
	}
}

// The key replaces a user's token that the context carries, and an address may
// be found by discovery.
func TestConnect(t *testing.T) {
	f, _ := start(t)
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	cratev1.RegisterBackendServiceServer(server, f)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	client, err := crate.Connect(crate.ClientConfig{Address: "disc:///crate", Key: "crate_sk_shop", Insecure: true},
		rpc.ClientOptions{Discoverer: disc.NewStatic(disc.Instance{Service: "crate", Addr: listener.Addr().String()})})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer user-token")
	if _, err := client.Upload(ctx, crate.Upload{Uploader: "u"}, strings.NewReader("abc")); err != nil {
		t.Fatal(err)
	}
	if f.auth[0] != "Bearer crate_sk_shop" {
		t.Error(f.auth)
	}
}

const (
	completed = `{"type":"file.completed","data":{"key":"u/K","size":3}}`
	deleted   = `{"type":"file.deleted","data":{"key":"u/K","reason":"expired"}}`
)

func TestEvents(t *testing.T) {
	var got []string
	e := crate.Events{
		FileCompleted: func(_ context.Context, m event.Message[event.FileCompletedData]) error {
			got = append(got, m.ID+" completed "+m.Data.Key)
			return nil
		},
		FileDeleted: func(_ context.Context, m event.Message[event.FileDeletedData]) error {
			got = append(got, m.ID+" deleted "+m.Data.Key+" "+string(m.Data.Reason))
			return errors.New("again")
		},
	}
	if err := e.Handle(t.Context(), "1", []byte(completed)); err != nil {
		t.Error(err)
	}
	if err := e.Dove()(t.Context(), dove.Message{ID: "2", Payload: []byte(deleted)}); err == nil || resil.IsStop(err) {
		t.Error(err)
	}
	if strings.Join(got, ", ") != "1 completed u/K, 2 deleted u/K expired" {
		t.Error(got)
	}
	for _, body := range []string{`{"type":"file.renamed","data":{}}`, completed} {
		if err := (crate.Events{}).Handle(t.Context(), "3", []byte(body)); err != nil {
			t.Errorf("%s: %v", body, err)
		}
	}
	if err := e.Dove()(t.Context(), dove.Message{Payload: []byte("{")}); !resil.IsStop(err) || !errors.Is(err, event.ErrMalformed) {
		t.Error(err)
	}
	if s := crate.Subjects("", "shop"); s != "crate.events.shop.>" {
		t.Error(s)
	}
	if crate.NewConsumer(nil, e, dove.ConsumerConfig{}) == nil {
		t.Error("no consumer")
	}
}

func TestWebhook(t *testing.T) {
	for _, w := range []crate.Webhook{{}, {Secrets: []string{"nope"}}} {
		if _, err := w.Handler(); err == nil {
			t.Errorf("%+v passes", w)
		}
	}
	secret := hail.NewSecret()
	h, err := crate.Webhook{
		Secrets: []string{secret.Encode()}, Logger: slog.New(slog.DiscardHandler),
		FileDeleted: func(context.Context, event.Message[event.FileDeletedData]) error { return errors.New("down") },
	}.Handler()
	if err != nil {
		t.Fatal(err)
	}
	post := func(body string, s hail.Secret) int {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(body))
		at := time.Now()
		r.Header.Set(hail.HeaderID, "m1")
		r.Header.Set(hail.HeaderTimestamp, strconv.FormatInt(at.Unix(), 10))
		r.Header.Set(hail.HeaderSignature, hail.Sign("m1", at, []byte(body), s))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for name, c := range map[string]struct {
		body   string
		secret hail.Secret
		want   int
	}{
		"an event": {completed, secret, 204}, "a failure": {deleted, secret, 500}, "not crate's": {completed, hail.NewSecret(), 401}, "malformed": {"{", secret, 204},
	} {
		if got := post(c.body, c.secret); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
}
