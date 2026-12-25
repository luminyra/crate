//go:build integration

package files_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/crate/event"
	"github.com/luminyra/crate/internal/adapter/outbound"
	"github.com/luminyra/crate/internal/adapter/persistence"
	"github.com/luminyra/crate/internal/adapter/persistence/migrations"
	"github.com/luminyra/crate/internal/adapter/storage"
	"github.com/luminyra/crate/internal/adapter/storage/s3test"
	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/hail"
	"github.com/luminyra/writ"
)

const (
	env = "CRATE_TEST_DATABASE_URL"
	mib = 1 << 20
	// single and part are the sizes at which the tests cut files.
	single = 6 * mib
	part   = 5 * mib
)

// counts is a Meter that remembers.
type counts struct {
	mu sync.Mutex
	m  map[string]int
}

func (c *counts) add(what ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]int{}
	}
	c.m[strings.Join(what, " ")]++
}

func (c *counts) get(what string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[what]
}

func (c *counts) Created(_ context.Context, app, purpose string) { c.add("created", app, purpose) }
func (c *counts) Refused(_ context.Context, app, reason string)  { c.add("refused", app, reason) }
func (c *counts) Completed(_ context.Context, s file.State)      { c.add("completed", s.App, s.Purpose) }
func (c *counts) Deleted(_ context.Context, s file.State, r file.Reason) {
	c.add("deleted", s.App, s.Purpose, string(r))
}

// variants is a Variants that names what it was asked for.
type variants struct{}

func (variants) Address(s file.State, v file.Variant, expires time.Time) string {
	return fmt.Sprintf("%s/%s?%d", s.Key, v.Name, expires.Unix())
}

// served are the rules of apps by ID.
type served map[string]files.App

func (s served) App(id string) (files.App, error) {
	app, ok := s[id]
	if !ok {
		return app, file.ErrUnknownApp
	}
	return app, nil
}

func (s served) Refresh(context.Context) error { return nil }

func (s served) IDs() []string { return slices.Sorted(maps.Keys(s)) }

// fixture is the use cases of two apps over PostgreSQL and an S3 server in the
// process, with a clock of its own that runs on.
type fixture struct {
	t     *testing.T
	ctx   context.Context
	s     *files.Service
	db    *cask.DB
	s3    *s3test.Server
	meter *counts
	skew  atomic.Int64
}

func (f *fixture) now() time.Time          { return time.Now().Add(time.Duration(f.skew.Load())) }
func (f *fixture) advance(d time.Duration) { f.skew.Add(int64(d)) }

func setUp(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, ctx: t.Context(), db: casktest.Open(t, env, migrations.FS), s3: s3test.New(t), meter: &counts{}}
	if _, err := f.db.Exec(f.ctx, `INSERT INTO apps (app_id, enabled, settings, private, revision, created_at, updated_at)
		SELECT id, true, '{}', '[]', 0, now(), now() FROM unnest(ARRAY['shop', 'blog']) id`); err != nil {
		t.Fatal(err)
	}
	st, err := storage.New(storage.Config{Config: f.s3.Config(), Timeout: 5 * time.Second, Lifetime: time.Hour, Window: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	queue, err := hail.NewQueue(f.db.Pool(), hail.QueueConfig{Table: "crate_webhooks", TxOf: f.db.TxOf})
	if err != nil {
		t.Fatal(err)
	}
	events := &outbound.Events{Queue: queue, Accepts: func(string, event.Type) bool { return true }}
	images, bucket := map[string]int64{"image/png": 20 * mib}, f.s3.Config().Bucket
	app := files.App{
		Limits: file.Limits{Uploads: 100, Bytes: 200 * mib},
		Purposes: map[string]file.Purpose{
			"photo":  {Name: "photo", Bucket: bucket, Uploaders: file.Uploaders{Users: true, Machines: true}, Downloads: file.ToApp, Types: images, Variants: []file.Variant{{Name: "thumb"}}},
			"secret": {Name: "secret", Bucket: bucket, Uploaders: file.Uploaders{Users: true}, Downloads: file.ToBackend, Types: images},
			"report": {Name: "report", Bucket: bucket, Downloads: file.ToBackend, Types: map[string]int64{"application/pdf": mib}, KeepDeleted: true},
			"draft":  {Name: "draft", Bucket: bucket, Uploaders: file.Uploaders{Users: true}, Downloads: file.ToApp, Types: images, Retention: 48 * time.Hour},
		},
	}
	f.s = &files.Service{
		Store: persistence.New(f.db), Storage: st, Variants: variants{}, Meter: f.meter, Apps: served{"shop": app, "blog": app},
		Rules:      file.Rules{SingleUpTo: single, PartSize: part, CompleteWithin: 24 * time.Hour},
		AddressTTL: 15 * time.Minute, Commit: events.Commit(f.db, nil), Now: f.now, Logger: slog.New(slog.DiscardHandler),
	}
	return f
}

func user(app, id string) files.Caller { return files.Caller{App: app, ID: id} }
func backend(app string) files.Caller  { return files.Caller{App: app, Backend: true} }

func (f *fixture) create(c files.Caller, purpose string, size int64) (files.Upload, error) {
	return f.s.CreateUpload(f.ctx, files.CreateUpload{Caller: c, Purpose: purpose, ContentType: "image/png", Size: size})
}

// send sends the parts of up with the bytes of data.
func (f *fixture) send(up files.Upload, data []byte) {
	f.t.Helper()
	for _, p := range up.Parts {
		if code := f.put(p, data[p.Offset:p.Offset+p.Size]); code != http.StatusOK {
			f.t.Fatalf("part %d: %d", p.Number, code)
		}
	}
}

func (f *fixture) put(p files.PartAddress, data []byte) int {
	f.t.Helper()
	req, err := http.NewRequestWithContext(f.ctx, p.Method, p.URL, bytes.NewReader(data))
	if err != nil {
		f.t.Fatal(err)
	}
	for k, v := range p.Headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// upload uploads and completes a file of size bytes.
func (f *fixture) upload(c files.Caller, purpose string, size int64) file.State {
	f.t.Helper()
	up, err := f.create(c, purpose, size)
	if err != nil {
		f.t.Fatal(err)
	}
	f.send(up, bytes.Repeat([]byte{7}, int(size)))
	st, err := f.s.CompleteUpload(f.ctx, c, up.File.Key)
	if err != nil {
		f.t.Fatal(err)
	}
	return st
}

func (f *fixture) usage(app, uploader string) file.Usage {
	f.t.Helper()
	u, err := f.s.Usage(f.ctx, app, uploader)
	if err != nil {
		f.t.Fatal(err)
	}
	return u
}

func (f *fixture) cleanUp() {
	f.t.Helper()
	if err := f.s.CleanUp(f.ctx, 10); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) stored(st file.State) bool { _, ok := f.s3.File(st.String()); return ok }

// events returns the types of the events queued for the apps' webhooks.
func (f *fixture) events() []string {
	f.t.Helper()
	got, err := f.db.List[string](f.ctx, "SELECT event_type || ' ' || COALESCE(convert_from(payload, 'UTF8')::jsonb #>> '{data,reason}', '') FROM crate_webhooks ORDER BY seq")
	if err != nil {
		f.t.Fatal(err)
	}
	return got
}

func (f *fixture) rows() int {
	f.t.Helper()
	n, err := f.db.Get[int](f.ctx, "SELECT count(*) FROM files")
	if err != nil {
		f.t.Fatal(err)
	}
	return n
}

func want(t *testing.T, what string, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Errorf("%s: %v, want %v", what, err, target)
	}
}

func TestUpload(t *testing.T) {
	f, ctx := setUp(t), t.Context()
	ada := user("shop", "ada")
	data := []byte("\x89PNG, or so it says")
	sum := sha256.Sum256(data)
	up, err := f.s.CreateUpload(ctx, files.CreateUpload{
		Caller: ada, Uploader: "bob", Purpose: "photo", ContentType: "image/png", Size: int64(len(data)),
		SHA256: base64.StdEncoding.EncodeToString(sum[:]), Name: "报告 1.png",
	})
	if err != nil || len(up.Parts) != 1 || up.File.Uploader != "ada" {
		t.Fatalf("%+v, %v", up, err)
	}
	key := up.File.Key
	_, err = f.s.CompleteUpload(ctx, ada, key)
	want(t, "nothing there", err, file.ErrNotUploaded)

	// The storage takes the announced file alone.
	if f.put(up.Parts[0], append(slices.Clone(data), '!')) < 400 || f.put(up.Parts[0], bytes.ToUpper(data)) < 400 || f.stored(up.File) {
		t.Error("another file was stored")
	}
	f.send(up, data)
	if found, err := f.s.Downloads(ctx, ada, []string{key}, nil); err != nil || len(found) != 0 {
		t.Errorf("a pending file has an address: %v, %v", found, err)
	}
	_, err = f.s.CompleteUpload(ctx, user("shop", "bob"), key)
	want(t, "another completes", err, file.ErrNotYours)
	for range 2 {
		if st, err := f.s.CompleteUpload(ctx, ada, key); err != nil || st.Status != file.Ready {
			t.Fatal(st, err)
		}
	}
	if u := f.usage("shop", "ada"); u != (file.Usage{Files: 1, Bytes: int64(len(data))}) {
		t.Errorf("usage %+v", u)
	}
	if got := f.events(); !slices.Equal(got, []string{"file.completed "}) {
		t.Errorf("events %q", got)
	}
	_, err = f.s.PartAddresses(ctx, ada, key, []int{1})
	want(t, "addresses of a completed upload", err, file.ErrCompleted)

	// Another user of the app reads it, under its name.
	found, err := f.s.Downloads(ctx, user("shop", "bob"), []string{"x", key, key}, []string{"thumb"})
	if err != nil || len(found) != 1 || !strings.HasPrefix(found[0].Variants["thumb"], key+"/thumb?") {
		t.Fatalf("%+v, %v", found, err)
	}
	resp, err := http.Get(found[0].URL) //nolint:noctx // A test.
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if d := resp.Header.Get("Content-Disposition"); !bytes.Equal(body, data) || !strings.HasPrefix(d, "inline; filename*=utf-8''") ||
		resp.Header.Get("Cache-Control") != "public, max-age=3600, immutable" {
		t.Errorf("%q %v", body, resp.Header)
	}
}

func TestMultipart(t *testing.T) {
	f, ctx := setUp(t), t.Context()
	ada := user("shop", "ada")
	data := bytes.Repeat([]byte("0123456789abcdef"), 12*mib/16)
	up, err := f.create(ada, "photo", 12*mib)
	if err != nil || len(up.Parts) != 3 || f.s3.Uploads() != 1 {
		t.Fatal(len(up.Parts), f.s3.Uploads(), err)
	}
	f.send(files.Upload{File: up.File, Parts: up.Parts[:2]}, data)
	_, err = f.s.CompleteUpload(ctx, ada, up.File.Key)
	want(t, "a part is missing", err, file.ErrNotUploaded)
	// A part of another size is refused by its address.
	if code := f.put(up.Parts[2], data[:3]); code < 400 {
		t.Errorf("a short part: %d", code)
	}
	again, err := f.s.PartAddresses(ctx, ada, up.File.Key, []int{3})
	if err != nil {
		t.Fatal(err)
	}
	f.send(files.Upload{Parts: again}, data)
	for _, n := range [][]int{nil, {0}, {4}, make([]int, 101)} {
		_, err := f.s.PartAddresses(ctx, ada, up.File.Key, n)
		want(t, fmt.Sprint("parts ", len(n)), err, file.ErrInvalid)
	}
	_, err = f.s.PartAddresses(ctx, user("shop", "bob"), up.File.Key, []int{1})
	want(t, "another's parts", err, file.ErrNotYours)

	// Two complete it at the same time; it counts once.
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := f.s.CompleteUpload(ctx, ada, up.File.Key); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got, _ := f.s3.File(up.File.String()); !bytes.Equal(got.Data, data) || got.ContentType != "image/png" || f.s3.Uploads() != 0 {
		t.Error("the file is another")
	}
	if u := f.usage("shop", ""); u != (file.Usage{Files: 1, Bytes: 12 * mib}) || f.meter.get("completed shop photo") != 1 {
		t.Errorf("usage %+v, metrics %v", u, f.meter.m)
	}

	// An abandoned one goes with its parts.
	left, err := f.create(ada, "photo", 12*mib)
	if err != nil {
		t.Fatal(err)
	}
	f.send(files.Upload{Parts: left.Parts[:1]}, data)
	f.advance(24*time.Hour + time.Second)
	_, err = f.s.CompleteUpload(ctx, ada, left.File.Key)
	want(t, "too late", err, file.ErrNotFound)
	f.cleanUp()
	if f.s3.Uploads() != 0 || f.rows() != 2 {
		t.Errorf("%d uploads, %d rows", f.s3.Uploads(), f.rows())
	}
	// Once nothing can arrive any more, it is forgotten.
	f.advance(file.Slack)
	f.cleanUp()
	if f.rows() != 1 || len(f.events()) != 1 {
		t.Errorf("%d rows, events %q", f.rows(), f.events())
	}
}

func TestRefusals(t *testing.T) {
	f, ctx := setUp(t), t.Context()
	machine := files.Caller{App: "shop", ID: "machine_1", Machine: true}
	for name, c := range map[string]struct {
		cmd  files.CreateUpload
		want error
	}{
		"unknown purpose":  {files.CreateUpload{Caller: user("shop", "u"), Purpose: "x"}, file.ErrUnknownPurpose},
		"unknown app":      {files.CreateUpload{Caller: user("other", "u"), Purpose: "photo"}, file.ErrUnknownApp},
		"machine":          {files.CreateUpload{Caller: machine, Purpose: "secret"}, file.ErrPurposeForbidden},
		"backend only":     {files.CreateUpload{Caller: user("shop", "u"), Purpose: "report"}, file.ErrPurposeForbidden},
		"type":             {files.CreateUpload{Caller: user("shop", "u"), Purpose: "photo", ContentType: "application/pdf", Size: 1}, file.ErrTypeNotAllowed},
		"size":             {files.CreateUpload{Caller: user("shop", "u"), Purpose: "photo", ContentType: "image/png", Size: 21 * mib}, file.ErrTooLarge},
		"backend's target": {files.CreateUpload{Caller: backend("shop"), Uploader: "a/b", Purpose: "photo", ContentType: "image/png", Size: 1}, file.ErrInvalid},
	} {
		_, err := f.s.CreateUpload(ctx, c.cmd)
		want(t, name, err, c.want)
	}
	if f.meter.get("refused shop CRATE_TYPE_NOT_ALLOWED") != 1 || f.rows() != 0 {
		t.Errorf("metrics %v, %d rows", f.meter.m, f.rows())
	}
	_, err := f.s.CompleteUpload(ctx, user("shop", "u"), "nonsense")
	want(t, "a malformed key", err, file.ErrInvalid)
	_, err = f.s.CompleteUpload(ctx, user("shop", "u"), "u/none")
	want(t, "no such file", err, file.ErrNotFound)
	_, err = f.s.Downloads(ctx, user("shop", "u"), []string{"u/x"}, []string{"huge"})
	want(t, "unknown variant", err, file.ErrInvalid)
	_, err = f.s.Downloads(ctx, user("shop", "u"), make([]string, 101), nil)
	want(t, "too many keys", err, file.ErrInvalid)
	_, err = f.s.Downloads(ctx, user("shop", "u"), nil, make([]string, 11))
	want(t, "too many variants", err, file.ErrInvalid)
	_, err = f.s.ListFiles(ctx, files.ListFiles{App: "shop", Size: 201})
	want(t, "too large a page", err, file.ErrInvalid)
	_, err = f.s.Usage(ctx, "shop", "a/b")
	want(t, "usage of nobody", err, file.ErrInvalid)

	// The storage is away: nothing is lost, and nothing is claimed.
	f.s3.SetDown(true)
	_, err = f.create(user("shop", "u"), "photo", 12*mib)
	want(t, "start without a storage", err, file.ErrUnavailable)
	f.s3.SetDown(false)
	up, err := f.create(user("shop", "u"), "photo", 3)
	if err != nil {
		t.Fatal(err)
	}
	f.send(up, []byte("abc"))
	f.s3.SetDown(true)
	_, err = f.s.CompleteUpload(ctx, user("shop", "u"), up.File.Key)
	want(t, "complete without a storage", err, file.ErrUnavailable)
	f.s3.SetDown(false)
	if _, err = f.s.CompleteUpload(ctx, user("shop", "u"), up.File.Key); err != nil {
		t.Error(err)
	}
}

// Of uploads at the same time, no more are allowed than the limits say, also
// over midnight, and the backend's do not count.
func TestDailyLimits(t *testing.T) {
	f, ctx := setUp(t), t.Context()
	app := f.s.Apps.(served)["shop"]
	app.Limits = file.Limits{Uploads: 5, Bytes: 1000}
	f.s.Apps.(served)["shop"] = app
	race := func(c files.Caller, n int, size int64) (allowed int) {
		var ok atomic.Int64
		var wg sync.WaitGroup
		for range n {
			wg.Go(func() {
				_, err := f.create(c, "photo", size)
				switch {
				case err == nil:
					ok.Add(1)
				case !errors.Is(err, file.ErrLimited):
					t.Error(err)
				}
			})
		}
		wg.Wait()
		return int(ok.Load())
	}
	if n := race(user("shop", "many"), 20, 1); n != 5 {
		t.Errorf("%d uploads of 5", n)
	}
	if n := race(user("shop", "large"), 20, 300); n != 3 {
		t.Errorf("%d uploads of 300 of 1000 bytes", n)
	}
	// The same ID in another app has limits of its own.
	if n := race(user("blog", "many"), 20, 1); n != 20 {
		t.Errorf("%d of 20 in the other app", n)
	}
	for range 10 {
		if _, err := f.s.CreateUpload(ctx, files.CreateUpload{Caller: backend("shop"), Uploader: "many", Purpose: "photo", ContentType: "image/png", Size: 5000}); err != nil {
			t.Fatal(err)
		}
	}
	f.advance(24 * time.Hour)
	if n := race(user("shop", "many"), 20, 1); n != 5 {
		t.Errorf("%d uploads of 5 on the next day", n)
	}
	// A replica whose clock is behind counts on the later day.
	f.advance(-24 * time.Hour)
	if n := race(user("shop", "many"), 5, 1); n != 0 {
		t.Errorf("%d more uploads by a slow clock", n)
	}
}

// Usage is right when files are completed and deleted at the same time.
func TestUsage(t *testing.T) {
	f, ctx := setUp(t), t.Context()
	ada := user("shop", "ada")
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Go(func() {
			up, err := f.create(ada, "photo", int64(i+1))
			if err != nil {
				t.Error(err)
				return
			}
			f.send(up, make([]byte, i+1))
			if _, err := f.s.CompleteUpload(ctx, ada, up.File.Key); err != nil {
				t.Error(err)
			}
			if i%2 == 0 {
				var twice sync.WaitGroup
				for _, c := range []files.Caller{ada, backend("shop")} {
					twice.Go(func() {
						if err := f.s.DeleteFile(ctx, c, up.File.Key); err != nil {
							t.Error(err)
						}
					})
				}
				twice.Wait()
			}
		})
	}
	wg.Wait()
	want := file.Usage{Files: 12}
	for i := 1; i < 24; i += 2 {
		want.Bytes += int64(i + 1)
	}
	if got := f.usage("shop", "ada"); got != want {
		t.Errorf("ada holds %+v, want %+v", got, want)
	}
	f.upload(user("shop", "bob"), "photo", 10)
	if got := f.usage("shop", ""); got.Files != 13 || got.Bytes != want.Bytes+10 {
		t.Errorf("the app holds %+v", got)
	}
	if got := f.usage("blog", ""); got != (file.Usage{}) {
		t.Errorf("the other app holds %+v", got)
	}
}

// A clean-up at the moment of a completion leaves either a file that is there,
// or none at all.
func TestCompleteVersusCleanUp(t *testing.T) {
	f, ctx := setUp(t), t.Context()
	ada := user("shop", "ada")
	for name, size := range map[string]int64{"one part": 3, "three parts": 12 * mib} {
		t.Run(name, func(t *testing.T) {
			up, err := f.create(ada, "photo", size)
			if err != nil {
				t.Fatal(err)
			}
			f.send(up, make([]byte, size))
			// The time to complete runs out while the storage is asked.
			var once sync.Once
			f.s3.OnHead(func(string) {
				once.Do(func() {
					f.advance(24*time.Hour + time.Second)
					f.cleanUp()
				})
			})
			defer f.s3.OnHead(nil)
			_, err = f.s.CompleteUpload(ctx, ada, up.File.Key)
			want(t, "completed a file that was cleaned up", err, file.ErrNotFound)
			if f.stored(up.File) || f.s3.Uploads() != 0 {
				t.Error("the file is left")
			}
		})
	}
	// Completed first, it stays.
	st := f.upload(ada, "photo", 3)
	f.advance(48 * time.Hour)
	f.cleanUp()
	if !f.stored(st) {
		t.Error("a completed file is gone")
	}
	// Both at once, many times.
	for range 20 {
		up, err := f.create(ada, "photo", 3)
		if err != nil {
			t.Fatal(err)
		}
		f.send(up, []byte("abc"))
		if _, err := f.db.Exec(ctx, "UPDATE files SET upload_until = now() + interval '1 hour', due_at = now() WHERE key = @key", cask.Args{"key": up.File.Key}); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Go(func() { _ = f.s.CleanUp(ctx, 10) })
		wg.Go(func() { _ = f.s.DeleteFile(ctx, ada, up.File.Key) })
		_, err = f.s.CompleteUpload(ctx, ada, up.File.Key)
		wg.Wait()
		if err != nil && !errors.Is(err, file.ErrNotFound) && !errors.Is(err, file.ErrNotUploaded) {
			t.Error(err)
		}
	}
	if u := f.usage("shop", "ada"); u.Files != 1 {
		t.Errorf("%+v held, want the one file", u)
	}
}

func TestCleanUp(t *testing.T) {
	f, ctx := setUp(t), t.Context()
	ada := user("shop", "ada")
	draft, photo := f.upload(ada, "draft", 3), f.upload(ada, "photo", 4)
	if !draft.ExpiresAt.Equal(draft.CompletedAt.Add(48 * time.Hour)) {
		t.Errorf("expires at %v", draft.ExpiresAt)
	}
	f.advance(48 * time.Hour)
	// Expired, it is gone for callers before the clean-up comes.
	if found, err := f.s.Downloads(ctx, ada, []string{draft.Key, photo.Key}, nil); err != nil || len(found) != 1 || found[0].File.Key != photo.Key {
		t.Errorf("%+v, %v", found, err)
	}
	_, err := f.s.File(ctx, backend("shop"), draft.Key)
	want(t, "an expired file", err, file.ErrNotFound)

	// While the storage is away the file waits.
	f.s3.SetDown(true)
	if err := f.s.CleanUp(ctx, 10); !errors.Is(err, file.ErrUnavailable) {
		t.Errorf("clean-up without a storage: %v", err)
	}
	f.s3.SetDown(false)
	f.cleanUp()
	if !f.stored(draft) {
		t.Error("removed before it is due again")
	}
	f.advance(5*time.Minute + time.Second)
	f.cleanUp()
	if f.stored(draft) || !f.stored(photo) || f.rows() != 1 {
		t.Errorf("draft %v, photo %v, %d rows", f.stored(draft), f.stored(photo), f.rows())
	}
	if got := f.events(); !slices.Equal(got, []string{"file.completed ", "file.completed ", "file.deleted expired"}) {
		t.Errorf("events %q", got)
	}
	if u := f.usage("shop", "ada"); u != (file.Usage{Files: 1, Bytes: 4}) || f.meter.get("deleted shop draft expired") != 1 {
		t.Errorf("usage %+v, metrics %v", u, f.meter.m)
	}

	// Deleted while its address still works, it is removed again later.
	up, err := f.create(ada, "photo", 3)
	if err != nil {
		t.Fatal(err)
	}
	f.send(up, []byte("abc"))
	if err := f.s.DeleteFile(ctx, ada, up.File.Key); err != nil {
		t.Fatal(err)
	}
	f.cleanUp()
	if f.stored(up.File) {
		t.Error("a deleted file is left")
	}
	f.send(up, []byte("abc"))
	f.advance(24*time.Hour + file.Slack)
	f.cleanUp()
	if f.stored(up.File) || f.rows() != 1 {
		t.Errorf("sent after its deletion: stored %v, %d rows", f.stored(up.File), f.rows())
	}
	// Deleting what is forgotten succeeds.
	if err := f.s.DeleteFile(ctx, ada, up.File.Key); err != nil {
		t.Error(err)
	}
	// Many failures in a row end a run.
	for range 8 {
		if err := f.s.DeleteFile(ctx, ada, f.upload(ada, "photo", 1).Key); err != nil {
			t.Fatal(err)
		}
	}
	f.s3.SetDown(true)
	before := len(f.s3.Requests())
	if err := f.s.CleanUp(ctx, 10); err == nil {
		t.Error("no error")
	}
	if n := len(f.s3.Requests()) - before; n != 5 {
		t.Errorf("%d requests to a storage that is away", n)
	}
}

func TestUploaderDeleted(t *testing.T) {
	f, ctx := setUp(t), t.Context()
	ada := user("shop", "ada")
	photo := f.upload(ada, "photo", 3)
	pending, err := f.create(ada, "secret", 12*mib)
	if err != nil {
		t.Fatal(err)
	}
	pdf, err := f.s.CreateUpload(ctx, files.CreateUpload{Caller: backend("shop"), Uploader: "ada", Purpose: "report", ContentType: "application/pdf", Size: 3})
	if err != nil {
		t.Fatal(err)
	}
	f.send(pdf, []byte("pdf"))
	if _, err := f.s.CompleteUpload(ctx, backend("shop"), pdf.File.Key); err != nil {
		t.Fatal(err)
	}
	old := f.upload(ada, "draft", 5)
	delete(f.s.Apps.(served)["shop"].Purposes, "draft") // both apps share the map
	other, bobs := f.upload(user("blog", "ada"), "photo", 3), f.upload(user("shop", "bob"), "photo", 3)

	for range 2 { // an event may come twice
		if err := f.s.UploaderDeleted(ctx, "shop", "ada"); err != nil {
			t.Fatal(err)
		}
	}
	f.cleanUp()
	if f.stored(photo) || f.s3.Uploads() != 0 {
		t.Error("files of the deleted user are left", pending.File.Key)
	}
	for name, st := range map[string]file.State{"kept": pdf.File, "of a purpose no longer configured": old, "of the other app": other, "of another user": bobs} {
		if !f.stored(st) {
			t.Errorf("the file %s is gone", name)
		}
	}
	if u := f.usage("shop", "ada"); u != (file.Usage{Files: 2, Bytes: 8}) {
		t.Errorf("usage %+v", u)
	}
	if n := slices.Index(f.events(), "file.deleted uploader_deleted"); n < 0 {
		t.Errorf("events %q", f.events())
	}
	_, err = f.create(ada, "photo", 1)
	want(t, "a deleted user uploads", err, file.ErrUploaderDeleted)
	_, err = f.s.CreateUpload(ctx, files.CreateUpload{Caller: backend("shop"), Uploader: "ada", Purpose: "photo", ContentType: "image/png", Size: 1})
	want(t, "the backend uploads for a deleted user", err, file.ErrUploaderDeleted)
	if _, err := f.create(user("blog", "ada"), "photo", 1); err != nil {
		t.Errorf("the user of the other app: %v", err)
	}
	// Events about nobody that crate knows change nothing.
	for _, id := range []files.Caller{{App: "none", ID: "u"}, {App: "shop"}, {App: "shop", ID: "a/b"}, {App: "shop", ID: file.Backend}} {
		if err := f.s.UploaderDeleted(ctx, id.App, id.ID); err != nil {
			t.Error(err)
		}
	}
	if _, err := f.s.CreateUpload(ctx, files.CreateUpload{Caller: backend("shop"), Purpose: "photo", ContentType: "image/png", Size: 1}); err != nil {
		t.Errorf("the backend's own: %v", err)
	}
}

// startHook is a storage that runs a function once a multipart upload started.
type startHook struct {
	files.Storage
	after func()
}

func (h startHook) Start(ctx context.Context, s file.State) (string, error) {
	id, err := h.Storage.Start(ctx, s)
	h.after()
	return id, err
}

// ward deletes the user while the storage starts their upload: nothing of it is
// left there.
func TestDeletedWhileStarting(t *testing.T) {
	f := setUp(t)
	f.s.Storage = startHook{f.s.Storage, func() {
		if err := f.s.UploaderDeleted(f.ctx, "shop", "ada"); err != nil {
			t.Error(err)
		}
	}}
	_, err := f.create(user("shop", "ada"), "photo", 12*mib)
	want(t, "an upload of a deleted user", err, file.ErrUploaderDeleted)
	if f.s3.Uploads() != 0 {
		t.Error("the multipart upload is left")
	}
}

// Each app sees its own files alone, also when the same person uses both.
func TestAppsApart(t *testing.T) {
	f, ctx := setUp(t), t.Context()
	st := f.upload(user("shop", "ada"), "photo", 3)
	for _, c := range []files.Caller{user("blog", "ada"), backend("blog")} {
		_, err := f.s.File(ctx, c, st.Key)
		want(t, "look up", err, file.ErrNotFound)
		_, err = f.s.CompleteUpload(ctx, c, st.Key)
		want(t, "complete", err, file.ErrNotFound)
		_, err = f.s.PartAddresses(ctx, c, st.Key, []int{1})
		want(t, "part addresses", err, file.ErrNotFound)
		if found, err := f.s.Downloads(ctx, c, []string{st.Key}, nil); err != nil || len(found) != 0 {
			t.Errorf("downloads: %v, %v", found, err)
		}
		if err := f.s.DeleteFile(ctx, c, st.Key); err != nil {
			t.Error(err)
		}
	}
	if page, err := f.s.ListFiles(ctx, files.ListFiles{App: "blog"}); err != nil || len(page.Files) != 0 {
		t.Errorf("list: %+v, %v", page, err)
	}
	if _, err := f.s.File(ctx, backend("shop"), st.Key); err != nil {
		t.Errorf("the other app deleted it: %v", err)
	}
}

func TestDownloadAccess(t *testing.T) {
	f, ctx := setUp(t), t.Context()
	ada, bob := user("shop", "ada"), user("shop", "bob")
	secret := f.upload(ada, "secret", 3)
	for name, c := range map[string]struct {
		files.Caller
		n int
	}{"the uploader": {ada, 1}, "another user": {bob, 0}, "the backend": {backend("shop"), 1}} {
		found, err := f.s.Downloads(ctx, c.Caller, []string{secret.Key}, nil)
		if err != nil || len(found) != c.n {
			t.Errorf("%s: %+v, %v", name, found, err)
		}
	}
	photo := f.upload(ada, "photo", 3)
	delete(f.s.Apps.(served)["shop"].Purposes, "photo")
	if found, err := f.s.Downloads(ctx, bob, []string{photo.Key}, nil); err != nil || len(found) != 0 {
		t.Errorf("a purpose no longer configured is open: %+v, %v", found, err)
	}
	if found, err := f.s.Downloads(ctx, ada, []string{photo.Key}, nil); err != nil || len(found) != 1 {
		t.Errorf("the uploader's own: %+v, %v", found, err)
	}
}

func TestList(t *testing.T) {
	f, ctx := setUp(t), t.Context()
	var keys []string
	for i := range 7 {
		purpose := "photo"
		if i%3 == 0 {
			purpose = "secret"
		}
		keys = append(keys, f.upload(user("shop", "ada"), purpose, 1).Key)
	}
	// Files completed at the same instant are told apart by their keys.
	if _, err := f.db.Exec(ctx, "UPDATE files SET completed_at = (SELECT max(completed_at) FROM files) WHERE purpose = 'secret'"); err != nil {
		t.Fatal(err)
	}
	f.upload(user("shop", "bob"), "photo", 1)
	if _, err := f.create(user("shop", "ada"), "photo", 1); err != nil {
		t.Fatal(err)
	}
	list := func(q files.ListFiles) (got []string) {
		t.Helper()
		for {
			page, err := f.s.ListFiles(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			for _, x := range page.Files {
				got = append(got, x.Key)
			}
			if q.After = page.Next; q.After.Key == "" {
				return got
			}
		}
	}
	for _, size := range []int{1, 2, 3, 7, 0} {
		got := list(files.ListFiles{App: "shop", Uploader: "ada", Size: size})
		if slices.Sort(got); !slices.Equal(got, slices.Sorted(slices.Values(keys))) {
			t.Errorf("by %d: %v", size, got)
		}
	}
	if got := list(files.ListFiles{App: "shop", Size: 2}); len(got) != 8 {
		t.Errorf("the app has %d files", len(got))
	}
	if got := list(files.ListFiles{App: "shop", Uploader: "ada", Purpose: "secret", Size: 1}); len(got) != 3 {
		t.Errorf("%d secrets", len(got))
	}
}

// What a command recorded and what the store kept agree on the version.
func TestConflict(t *testing.T) {
	f, ctx := setUp(t), t.Context()
	store := f.s.Store
	id := f.upload(user("shop", "ada"), "photo", 1).ID
	a, err := store.Load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.Load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	a.Delete(file.ByBackend, f.now())
	b.Delete(file.ByUploader, f.now())
	if err := store.Save(ctx, a); err != nil {
		t.Fatal(err)
	}
	want(t, "a lost race", store.Save(ctx, b), writ.ErrConflict)
	if err := store.Hold(ctx, "shop", "nobody", 1, 1); err == nil {
		t.Error("counted for nobody")
	}
}
