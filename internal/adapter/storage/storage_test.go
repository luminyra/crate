package storage_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/crate/internal/adapter/storage"
	"github.com/luminyra/crate/internal/adapter/storage/s3test"
	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/domain/file"
)

const mib = 1 << 20

func open(t *testing.T, s3 *s3test.Server, edit func(*storage.Config)) *storage.Storage {
	t.Helper()
	cfg := storage.Config{Config: s3.Config(), Timeout: 5 * time.Second, Lifetime: time.Hour, Window: time.Hour}
	if edit != nil {
		edit(&cfg)
	}
	s, err := storage.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func state(contentType, name string) file.State {
	return file.State{App: "shop", Key: "u1/K", ContentType: contentType, Name: name, Size: 3, Bucket: s3test.Bucket}
}

// An address stays the same within a window, so that it can be cached, and
// works for the lifetime after it.
func TestDownloadAddress(t *testing.T) {
	now := time.Date(2026, 12, 24, 8, 0, 1, 0, time.UTC)
	s := open(t, s3test.New(t), func(c *storage.Config) { c.Now = func() time.Time { return now } })
	first, err := s.DownloadAddress(state("image/png", ""), true)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(59 * time.Minute)
	if again, _ := s.DownloadAddress(state("image/png", ""), true); again.URL != first.URL || !again.ExpiresAt.Equal(first.ExpiresAt) || again.ExpiresAt.Sub(now) < time.Hour {
		t.Errorf("another address, or a short one: %v", again.ExpiresAt)
	}
	now = now.Add(time.Minute)
	if later, _ := s.DownloadAddress(state("image/png", ""), true); later.URL == first.URL {
		t.Error("the same address in the next window")
	}
	for _, c := range []struct {
		contentType, name  string
		shared             bool
		disposition, scope string
	}{
		{"image/png", "", true, "inline", "public"},
		{"video/mp4", "a.mp4", false, "inline; filename=a.mp4", "private"},
		{"application/pdf", "", false, "attachment", "private"},
		{"application/pdf", "Q3 报告.pdf", false, "attachment; filename*=utf-8''Q3%20%E6%8A%A5%E5%91%8A.pdf", "private"},
		{"text/plain", "", true, "attachment", "public"},
	} {
		a, err := s.DownloadAddress(state(c.contentType, c.name), c.shared)
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(a.URL)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		if u.Path != "/"+s3test.Bucket+"/shop/u1/K" || q.Get("response-content-type") != c.contentType || q.Get("response-content-disposition") != c.disposition ||
			q.Get("response-cache-control") != c.scope+", max-age=3600, immutable" {
			t.Errorf("%s %q: %s %v", c.contentType, c.name, u.Path, q)
		}
	}
}

// An operator's address works from now on, for as long as was asked, and is
// kept by no cache.
func TestOperatorAddress(t *testing.T) {
	now := time.Date(2026, 12, 24, 8, 59, 1, 0, time.UTC)
	s := open(t, s3test.New(t), func(c *storage.Config) {
		c.Now = func() time.Time { return now }
		c.PublicEndpoint = "http://127.0.0.1:1"
	})
	for _, c := range []struct {
		contentType, name string
		attachment        bool
		disposition       string
	}{
		{"image/png", "a.png", false, "inline; filename=a.png"},
		{"image/png", "a.png", true, "attachment; filename=a.png"},
		{"application/pdf", "", false, "inline"},
		{"text/plain", "", false, "attachment"},
		{"application/zip", "", false, "attachment"},
	} {
		a, err := s.OperatorAddress(state(c.contentType, c.name), c.attachment, 5*time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(a.URL)
		if err != nil {
			t.Fatal(err)
		}
		if q := u.Query(); u.Host != "127.0.0.1:1" || !a.ExpiresAt.Equal(now.Add(5*time.Minute)) || q.Get("response-content-type") != c.contentType ||
			q.Get("response-content-disposition") != c.disposition || q.Get("response-cache-control") != "private, no-store" {
			t.Errorf("%s: %v %v", c.contentType, a.ExpiresAt, q)
		}
	}
}

// Clients get addresses at the public endpoint, and crate itself uses its own.
func TestPublicEndpoint(t *testing.T) {
	s3 := s3test.New(t)
	s := open(t, s3, func(c *storage.Config) { c.PublicEndpoint = "http://127.0.0.1:1" })
	st := state("image/png", "")
	up, err := s.PartAddress(st, file.Part{Number: 1, Size: 3}, time.Minute)
	down, derr := s.DownloadAddress(st, true)
	if err != nil || derr != nil || !strings.HasPrefix(up.URL, "http://127.0.0.1:1/") || !strings.HasPrefix(down.URL, "http://127.0.0.1:1/") {
		t.Errorf("%s %v, %s %v", up.URL, err, down.URL, derr)
	}
	s3.Put(st.String(), s3test.File{ContentType: "image/png", Data: []byte("abc")})
	if o, err := s.Head(t.Context(), st); err != nil || o.Size != 3 || o.ContentType != "image/png" {
		t.Error(o, err)
	}
}

// With a gateway in front of the storage, every address leads there, those of
// parts included, and crate's own requests do not.
func TestPublicURL(t *testing.T) {
	s3 := s3test.New(t)
	s := open(t, s3, func(c *storage.Config) { c.PublicURL = "https://files.example.com/media" })
	st := state("image/png", "")
	up, err := s.PartAddress(st, file.Part{Number: 1, Size: 3}, time.Minute)
	down, derr := s.DownloadAddress(st, true)
	st.UploadID = "u"
	part, perr := s.PartAddress(st, file.Part{Number: 2, Size: 3}, time.Minute)
	for _, a := range []files.Address{up, down, part} {
		if !strings.HasPrefix(a.URL, "https://files.example.com/media/"+st.String()+"?") {
			t.Error(a.URL)
		}
	}
	if err != nil || derr != nil || perr != nil {
		t.Error(err, derr, perr)
	}
	st.UploadID = ""
	s3.Put(st.String(), s3test.File{ContentType: "image/png", Data: []byte("abc")})
	if o, err := s.Head(t.Context(), st); err != nil || o.Size != 3 {
		t.Error(o, err)
	}
}

func TestMultipart(t *testing.T) {
	s3 := s3test.New(t)
	s, ctx := open(t, s3, nil), t.Context()
	st := state("video/mp4", "")
	st.Size, st.PartSize = 11*mib, 5*mib
	id, err := s.Start(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	st.UploadID = id
	if err := s.Finish(ctx, st); !errors.Is(err, file.ErrNotUploaded) {
		t.Errorf("finished without parts: %v", err)
	}
	for n := 1; n <= 3; n++ {
		p, _ := st.Part(n)
		a, err := s.PartAddress(st, p, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, a.Method, a.URL, strings.NewReader(strings.Repeat("x", int(p.Size))))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatal(resp, err)
		}
		_ = resp.Body.Close()
	}
	// Twice: the second finds the upload gone, which may mean finished.
	for range 2 {
		if err := s.Finish(ctx, st); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Abort(ctx, st); err != nil {
		t.Errorf("abort a finished upload: %v", err)
	}
	if o, err := s.Head(ctx, st); err != nil || o.Size != st.Size || o.ContentType != "video/mp4" {
		t.Error(o, err)
	}
	for range 2 {
		if err := s.Remove(ctx, st); err != nil {
			t.Error(err)
		}
	}
	if _, err := s.Head(ctx, st); !errors.Is(err, file.ErrNotUploaded) {
		t.Error(err)
	}
}

func TestUnavailable(t *testing.T) {
	s3 := s3test.New(t)
	s, st := open(t, s3, nil), state("image/png", "")
	st.PartSize, st.UploadID = 5*mib, "u"
	s3.SetDown(true)
	calls := map[string]func(context.Context) error{
		"start":  func(ctx context.Context) error { _, err := s.Start(ctx, st); return err },
		"finish": func(ctx context.Context) error { return s.Finish(ctx, st) },
		"abort":  func(ctx context.Context) error { return s.Abort(ctx, st) },
		"head":   func(ctx context.Context) error { _, err := s.Head(ctx, st); return err },
		"remove": func(ctx context.Context) error { return s.Remove(ctx, st) },
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	for name, call := range calls {
		if err := call(t.Context()); !errors.Is(err, file.ErrUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
		// The end of the call is no fault of the storage.
		if err := call(gone); err == nil || errors.Is(err, file.ErrUnavailable) {
			t.Errorf("%s after the call ended: %v", name, err)
		}
	}
	cfg := storage.Config{Config: s3.Config(), PublicEndpoint: "ftp://x", Window: time.Hour}
	if _, err := storage.New(cfg); err == nil {
		t.Error("a public endpoint that is no URL passes")
	}
	cfg.Bucket = ""
	if _, err := storage.New(cfg); err == nil {
		t.Error("no bucket passes")
	}
}

// A file is read from and removed in the bucket that it was uploaded to, and is
// out of reach, not gone, when the configuration does not list that one.
func TestBuckets(t *testing.T) {
	s3 := s3test.New(t)
	both, one := open(t, s3, func(c *storage.Config) { c.Buckets = []string{s3test.Other} }), open(t, s3, nil)
	if !both.Has(s3test.Bucket) || !both.Has(s3test.Other) || one.Has(s3test.Other) || one.Has("") {
		t.Error("the buckets are not those of the configuration")
	}
	st := state("image/png", "")
	st.Bucket = s3test.Other
	s3.Put(s3test.Other+":"+st.String(), s3test.File{ContentType: "image/png", Data: []byte("abc")})
	if a, err := both.DownloadAddress(st, true); err != nil || !strings.Contains(a.URL, "/"+s3test.Other+"/"+st.String()+"?") {
		t.Errorf("%s, %v", a.URL, err)
	}
	if o, err := both.Head(t.Context(), st); err != nil || o.Size != 3 {
		t.Errorf("%+v, %v", o, err)
	}
	for what, try := range map[string]func() error{
		"part":     func() error { _, err := one.PartAddress(st, file.Part{Number: 1, Size: 3}, time.Minute); return err },
		"download": func() error { _, err := one.DownloadAddress(st, true); return err },
		"operator": func() error { _, err := one.OperatorAddress(st, false, time.Minute); return err },
		"start":    func() error { _, err := one.Start(t.Context(), st); return err },
		"finish":   func() error { return one.Finish(t.Context(), st) },
		"abort":    func() error { return one.Abort(t.Context(), st) },
		"head":     func() error { _, err := one.Head(t.Context(), st); return err },
		"remove":   func() error { return one.Remove(t.Context(), st) },
	} {
		if err := try(); !errors.Is(err, file.ErrUnavailable) {
			t.Errorf("%s in a bucket that is not listed: %v", what, err)
		}
	}
	if err := both.Remove(t.Context(), st); err != nil {
		t.Error(err)
	}
	if _, ok := s3.File(s3test.Other + ":" + st.String()); ok {
		t.Error("the file is still there")
	}
}
