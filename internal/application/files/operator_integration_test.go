//go:build integration

package files_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/crate/internal/adapter/persistence"
	"github.com/luminyra/crate/internal/adapter/persistence/migrations"
	"github.com/luminyra/crate/internal/application/audit"
	"github.com/luminyra/crate/internal/application/console"
	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/wake"
)

// operators gives f an audit log and returns the use cases of its console.
func (f *fixture) operators() *console.Service {
	f.t.Helper()
	store, err := wake.NewSQL(f.db, wake.SQLConfig{Table: "crate_audit"})
	if err != nil {
		f.t.Fatal(err)
	}
	log, err := wake.New(store, wake.Options{Now: f.now})
	if err != nil {
		f.t.Fatal(err)
	}
	f.s.Audit = log
	c := &console.Service{Store: persistence.New(f.db), Audit: log, KeepAudit: 365 * 24 * time.Hour, Now: f.now}
	for _, id := range []string{"shop", "blog"} {
		app := console.App{ID: id, Limits: f.s.Apps[id].Limits}
		for _, name := range slices.Sorted(maps.Keys(f.s.Apps[id].Purposes)) {
			app.Purposes = append(app.Purposes, console.Purpose{Purpose: f.s.Apps[id].Purposes[name]})
		}
		c.Apps = append(c.Apps, app)
	}
	return c
}

func operator(ctx context.Context) context.Context {
	return wake.WithOrigin(ctx, wake.Origin{Actor: wake.UserActor("root")})
}

func (f *fixture) overview(c *console.Service, app string) console.Overview {
	f.t.Helper()
	o, err := c.Overview(f.ctx, app)
	if err != nil {
		f.t.Fatal(err)
	}
	return o
}

// The schema has wake's tables as wake makes them.
func TestAuditSchema(t *testing.T) {
	f := setUp(t)
	store, err := wake.NewSQL(f.db, wake.SQLConfig{Table: "crate_audit"})
	if err != nil {
		t.Fatal(err)
	}
	schema, err := fs.ReadFile(migrations.FS, "0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range store.Schema() {
		if !strings.Contains(string(schema), stmt) {
			t.Errorf("the schema lacks %s", stmt)
		}
	}
}

// The counters say what a scan of the files would, whatever becomes of them.
func TestOverview(t *testing.T) {
	f := setUp(t)
	c := f.operators()
	ada, bob := user("shop", "ada"), user("shop", "bob")
	first := f.upload(ada, "photo", 5)
	f.upload(bob, "photo", 7)
	f.upload(backend("shop"), "secret", 11)
	f.upload(user("blog", "ada"), "photo", 13)
	if _, err := f.create(ada, "photo", 17); err != nil { // abandoned, below
		t.Fatal(err)
	}
	dropped, err := f.create(ada, "photo", 19)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := f.s.DeleteFile(f.ctx, ada, first.Key); err != nil {
			t.Fatal(err)
		}
		if err := f.s.DeleteFile(f.ctx, ada, dropped.File.Key); err != nil {
			t.Fatal(err)
		}
	}
	o := f.overview(c, "")
	if len(o.Apps) != 2 || o.Apps[0].Usage != (file.Usage{Files: 2, Bytes: 18}) || o.Apps[1].Usage != (file.Usage{Files: 1, Bytes: 13}) {
		t.Errorf("%+v", o.Apps)
	}
	purposes := map[string]console.Held{}
	for _, p := range o.Apps[0].Purposes {
		purposes[p.Purpose] = p
	}
	if len(purposes) != 4 || purposes["photo"].Usage != (file.Usage{Files: 1, Bytes: 7}) || purposes["secret"].Bytes != 11 || purposes["draft"].Files != 0 || !purposes["draft"].Configured {
		t.Errorf("%+v", purposes)
	}
	today := console.Uploads{All: 6, Completed: 4, Abandoned: 1, Bytes: 36}
	if len(o.Days) != console.Days || o.Days[console.Days-1].Uploads != today || o.Total != today || o.Total.Pending() != 1 {
		t.Errorf("%+v %+v", o.Days[len(o.Days)-1], o.Total)
	}
	if o := f.overview(c, "blog"); len(o.Apps) != 1 || o.Total.All != 1 {
		t.Errorf("one app: %+v", o)
	}
	if _, err := c.Overview(f.ctx, "none"); !errors.Is(err, file.ErrUnknownApp) {
		t.Error(err)
	}

	// Another day: the upload is given up, and counts for the day it began. The
	// purpose is gone from the configuration and still holds files.
	f.advance(25 * time.Hour)
	f.cleanUp()
	c.Apps[0].Purposes = c.Apps[0].Purposes[:1]
	o = f.overview(c, "shop")
	if got := o.Days[console.Days-2].Uploads; got != (console.Uploads{All: 5, Completed: 3, Abandoned: 2, Bytes: 23}) || o.Days[console.Days-1].All != 0 {
		t.Errorf("the day before: %+v", got)
	}
	if p := o.Apps[0].Purposes; len(p) != 3 || p[1].Configured || p[1].Purpose != "photo" || p[1].Files != 1 {
		t.Errorf("%+v", p)
	}
	// It is no part of the last 30 days for good, nor kept.
	f.advance(100 * 24 * time.Hour)
	if o := f.overview(c, ""); o.Total.All != 0 || o.Apps[0].Files != 2 {
		t.Errorf("%+v", o)
	}
	if err := c.Housekeep(f.ctx); err != nil {
		t.Fatal(err)
	}
	if n, err := f.db.Get[int](f.ctx, "SELECT count(*) FROM upload_days"); err != nil || n != 0 {
		t.Error(n, err)
	}
}

// Many who upload, complete and delete at once neither wait for each other in a
// circle nor count wrong.
func TestCountersAtOnce(t *testing.T) {
	f := setUp(t)
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			who := user("shop", fmt.Sprintf("u%d", i%3)) // each in several places
			for n := range 6 {
				up, err := f.create(who, "photo", int64(n+1))
				if err != nil {
					t.Error(err)
					return
				}
				if n%3 == 0 {
					continue
				}
				for _, p := range up.Parts {
					req, _ := http.NewRequestWithContext(f.ctx, p.Method, p.URL, bytes.NewReader(make([]byte, p.Size)))
					for k, v := range p.Headers {
						req.Header.Set(k, v)
					}
					resp, err := http.DefaultClient.Do(req)
					if err != nil {
						t.Error(err)
						return
					}
					_ = resp.Body.Close()
				}
				if _, err := f.s.CompleteUpload(f.ctx, who, up.File.Key); err != nil {
					t.Error(err)
				}
				if n%3 == 1 {
					if err := f.s.DeleteFile(f.ctx, who, up.File.Key); err != nil {
						t.Error(err)
					}
				}
			}
		})
	}
	wg.Wait()
	const compare = `SELECT count(*) FROM
		(SELECT app_id, purpose, sum(files) AS files, sum(bytes) AS bytes FROM purpose_totals GROUP BY app_id, purpose) t
		FULL JOIN (SELECT app_id, purpose, count(*) AS files, sum(size) AS bytes FROM files WHERE status = 'ready' GROUP BY app_id, purpose) f
		USING (app_id, purpose) WHERE t.files IS DISTINCT FROM f.files OR t.bytes IS DISTINCT FROM f.bytes`
	if n, err := f.db.Get[int](f.ctx, compare); err != nil || n != 0 {
		t.Errorf("%d purposes are counted wrong: %v", n, err)
	}
	if got := f.overview(f.operators(), "shop").Total; got.All != 72 || got.Completed != 48 || got.Pending() != 24 {
		t.Errorf("%+v", got)
	}
}

func TestDeleteByOperator(t *testing.T) {
	f := setUp(t)
	c, ctx := f.operators(), operator(t.Context())
	st := f.upload(user("shop", "ada"), "photo", 5)
	for _, reason := range []string{"", "  ", strings.Repeat("ü", files.MaxReason+1), "a\x00"} {
		_, err := f.s.DeleteByOperator(ctx, st.ID, reason)
		want(t, "a bad reason", err, file.ErrInvalid)
	}
	_, err := f.s.DeleteByOperator(ctx, file.ID{App: "blog", Key: st.Key}, "x")
	want(t, "another app's", err, file.ErrNotFound)

	// Without a record there is no change, nor event.
	log := f.s.Audit
	f.s.Audit = broken{}
	if _, err := f.s.DeleteByOperator(ctx, st.ID, "x"); err == nil {
		t.Error("deleted without a record")
	}
	if u := f.usage("shop", "ada"); u.Files != 1 {
		t.Errorf("%+v", u)
	}
	f.s.Audit = log

	for range 2 { // the second time changes nothing
		got, err := f.s.DeleteByOperator(ctx, st.ID, " spam ")
		if err != nil || got.Status != file.Deleted {
			t.Fatal(got, err)
		}
	}
	if got := f.events(); !slices.Equal(got, []string{"file.completed ", "file.deleted operator"}) {
		t.Errorf("events: %q", got)
	}
	if u := f.usage("shop", "ada"); u != (file.Usage{}) || f.meter.get("deleted shop photo operator") != 1 {
		t.Errorf("%+v", u)
	}
	f.cleanUp()
	if f.stored(st) {
		t.Error("the file is still stored")
	}
	// One that was never completed goes too, with its parts, and no event.
	big, err := f.create(user("shop", "ada"), "photo", 11*mib)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.DeleteByOperator(ctx, big.File.ID, "stuck"); err != nil {
		t.Fatal(err)
	}
	f.cleanUp()
	if len(f.events()) != 2 {
		t.Errorf("events: %q", f.events())
	}

	page, err := c.AuditEvents(ctx, wake.Query{Stream: "shop"})
	if err != nil || len(page.Events) != 2 {
		t.Fatal(page, err)
	}
	e := page.Events[1]
	if e.Actor.ID != "root" || e.Action != audit.DeleteFile || e.Resource.ID != st.Key || e.Reason != "spam" || e.Attrs["state"] != "ready" || e.Attrs["uploader"] != "ada" ||
		page.Events[0].Attrs["state"] != "pending" {
		t.Errorf("%+v", page.Events)
	}

	// Once nothing is left of it, it is not found. The log keeps it for a year.
	f.advance(26 * time.Hour)
	f.cleanUp()
	_, err = f.s.DeleteByOperator(ctx, st.ID, "x")
	want(t, "a forgotten one", err, file.ErrNotFound)
	for _, left := range []int{2, 0} {
		if err := c.Housekeep(ctx); err != nil {
			t.Fatal(err)
		}
		if page, err := c.AuditEvents(ctx, wake.Query{}); err != nil || len(page.Events) != left {
			t.Errorf("%d events, want %d: %v", len(page.Events), left, err)
		}
		f.advance(365 * 24 * time.Hour)
	}
}

// broken is an audit log that is away.
type broken struct{}

func (broken) Record(context.Context, wake.Event) (wake.Event, error) {
	return wake.Event{}, errors.New("no log")
}

func TestOpenFile(t *testing.T) {
	f := setUp(t)
	c, ctx := f.operators(), operator(t.Context())
	st := f.upload(user("shop", "ada"), "secret", 5)
	photo := f.upload(user("shop", "ada"), "photo", 5)
	o, err := f.s.OpenFile(ctx, files.OpenFile{ID: st.ID, Reason: "ticket 7"})
	if err != nil {
		t.Fatal(err)
	}
	if left := o.ExpiresAt.Sub(f.now()); left <= 4*time.Minute || left > 5*time.Minute || len(o.Variants) != 0 {
		t.Errorf("%v %v", left, o.Variants)
	}
	resp, err := http.Get(o.URL) //nolint:noctx // A test.
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(body) != 5 || resp.Header.Get("Cache-Control") != "private, no-store" || resp.Header.Get("Content-Disposition") != "inline" {
		t.Errorf("%d %q %v", resp.StatusCode, body, resp.Header)
	}
	o, err = f.s.OpenFile(ctx, files.OpenFile{ID: photo.ID, Attachment: true})
	u, uerr := url.Parse(o.URL)
	if err != nil || uerr != nil || u.Query().Get("response-content-disposition") != "attachment" || !strings.HasPrefix(o.Variants["thumb"], photo.Key+"/thumb?") {
		t.Errorf("%+v %v", o, err)
	}

	pending, err := f.create(user("shop", "ada"), "photo", 5)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.s.OpenFile(ctx, files.OpenFile{ID: pending.File.ID})
	want(t, "one that is not there", err, file.ErrNotUploaded)
	draft := f.upload(user("shop", "ada"), "draft", 5)
	f.advance(49 * time.Hour)
	_, err = f.s.OpenFile(ctx, files.OpenFile{ID: draft.ID})
	want(t, "an expired one", err, file.ErrNotFound)
	_, err = f.s.OpenFile(ctx, files.OpenFile{ID: st.ID, Reason: strings.Repeat("x", 501)})
	want(t, "a long reason", err, file.ErrInvalid)

	// No record, no address.
	page, err := c.AuditEvents(ctx, wake.Query{Action: audit.OpenFile})
	if err != nil || len(page.Events) != 2 || page.Events[1].Reason != "ticket 7" || page.Events[1].Resource.ID != st.Key || page.Events[1].Actor.ID != "root" {
		t.Errorf("%+v %v", page, err)
	}
	f.s.Audit = broken{}
	if o, err := f.s.OpenFile(ctx, files.OpenFile{ID: st.ID}); err == nil || o.URL != "" {
		t.Errorf("an address without a record: %+v", o)
	}
}

// Every combination of filters finds the files that a scan would, in order,
// page by page, however few files a page may look at.
func TestSearch(t *testing.T) {
	f := setUp(t)
	c := f.operators()
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if _, err := f.db.Exec(f.ctx, `INSERT INTO files (app_id, key, uploader, purpose, content_type, size, status, created_at, upload_until, completed_at, deleted_at, version)
		SELECT CASE WHEN i % 10 = 0 THEN 'blog' ELSE 'shop' END, 'u' || i % 7 || '/K' || i, 'u' || i % 7, (ARRAY['photo', 'report', 'gone'])[1 + i % 3],
			(ARRAY['image/png', 'image/jpeg', 'application/pdf', 'imagery/x'])[1 + i % 4], 1 + i % 13, (ARRAY['ready', 'ready', 'pending', 'ready', 'deleted'])[1 + i % 5],
			-- Three at an instant.
			'2026-12-01Z'::timestamptz + (i / 3) * interval '1 hour', '2027-01-01Z', '2026-12-02Z', NULL, 1 FROM generate_series(1, 300) i`); err != nil {
		t.Fatal(err)
	}
	all, err := f.db.List[string](f.ctx, "SELECT key FROM files WHERE app_id = 'shop' ORDER BY created_at DESC, key DESC")
	if err != nil || len(all) != 270 {
		t.Fatal(len(all), err)
	}
	byKey := map[string]file.State{}
	for _, k := range all {
		d, err := c.File(f.ctx, file.ID{App: "shop", Key: k})
		if err != nil {
			t.Fatal(err)
		}
		byKey[k] = d.File
	}
	matches := func(q console.Search, s file.State) bool {
		top, _, _ := strings.Cut(s.ContentType, "/")
		return (q.Uploader == "" || q.Uploader == s.Uploader) && (q.Purpose == "" || q.Purpose == s.Purpose) && (q.Family == "" || q.Family == top) &&
			(q.Status == "" || q.Status == s.Status) && (q.Since.IsZero() || !s.CreatedAt.Before(q.Since)) && (q.Until.IsZero() || s.CreatedAt.Before(q.Until))
	}
	for i := range 1 << 7 {
		q := console.Search{App: "shop", Size: 9}
		for bit, set := range []func(){
			func() { q.Uploader = "u3" }, func() { q.Purpose = "report" }, func() { q.Family = "image" }, func() { q.Status = file.Ready },
			func() { q.Since, q.Until = start.Add(20*time.Hour), start.Add(70*time.Hour) }, func() { q.Order = console.Largest }, func() { q.Status = file.Pending },
		} {
			if i>>bit&1 == 1 {
				set()
			}
		}
		var want []string
		for _, k := range all {
			if matches(q, byKey[k]) {
				want = append(want, k)
			}
		}
		if q.Order == console.Largest {
			if q.Uploader != "" {
				if _, err := c.Search(f.ctx, q); !errors.Is(err, file.ErrInvalid) {
					t.Errorf("the largest of an uploader: %v", err)
				}
				continue
			}
			slices.SortFunc(want, func(a, b string) int {
				if d := byKey[b].Size - byKey[a].Size; d != 0 {
					return int(d)
				}
				return strings.Compare(b, a)
			})
		}
		for _, c.Scan = range []int{1, 20, 0} {
			var got []string
			at := q
			for pages := 0; ; pages++ {
				page, err := c.Search(f.ctx, at)
				if err != nil {
					t.Fatalf("%+v: %v", at, err)
				}
				if len(page.Files) > q.Size || pages > len(all) {
					t.Fatalf("%+v: %d files, page %d", q, len(page.Files), pages)
				}
				for _, s := range page.Files {
					got = append(got, s.Key)
				}
				if at.After = page.Next; at.After.Key == "" {
					break
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("%+v by %d: %d files, want %d", q, c.Scan, len(got), len(want))
			}
		}
	}
	for name, q := range map[string]console.Search{
		"size": {Size: 201}, "uploader": {Uploader: "a/b"}, "purpose": {Purpose: "a b"}, "family": {Family: "image/png"}, "days": {Since: start, Until: start},
	} {
		q.App = "shop"
		_, err := c.Search(f.ctx, q)
		want(t, name, err, file.ErrInvalid)
	}
	_, err = c.Search(f.ctx, console.Search{App: "none"})
	want(t, "no app", err, file.ErrUnknownApp)
}

func TestUploader(t *testing.T) {
	f := setUp(t)
	c := f.operators()
	st := f.upload(user("shop", "ada"), "photo", 5)
	f.upload(backend("shop"), "secret", 3)
	u, err := c.Uploader(f.ctx, "shop", "ada")
	if err != nil || u.Held != (file.Usage{Files: 1, Bytes: 5}) || u.Today != (file.Usage{Files: 1, Bytes: 5}) || u.Deleted || u.Limits == nil || u.Limits.Uploads != 100 {
		t.Errorf("%+v %v", u, err)
	}
	if u, err := c.Uploader(f.ctx, "shop", file.Backend); err != nil || u.Held.Files != 1 || u.Today.Files != 0 || u.Limits != nil {
		t.Errorf("%+v %v", u, err)
	}
	if u, err := c.Uploader(f.ctx, "blog", "ada"); err != nil || u.Held.Files != 0 {
		t.Errorf("%+v %v", u, err)
	}
	f.advance(24 * time.Hour)
	if u, err := c.Uploader(f.ctx, "shop", "ada"); err != nil || u.Held.Files != 1 || u.Today.Files != 0 {
		t.Errorf("the next day: %+v %v", u, err)
	}
	if err := f.s.UploaderDeleted(f.ctx, "shop", "ada"); err != nil {
		t.Fatal(err)
	}
	if u, err := c.Uploader(f.ctx, "shop", "ada"); err != nil || !u.Deleted || u.Held.Files != 0 {
		t.Errorf("deleted: %+v %v", u, err)
	}
	// Their file is seen until it is forgotten.
	if d, err := c.File(f.ctx, st.ID); err != nil || !d.UploaderDeleted || d.File.Status != file.Deleted || !d.Configured {
		t.Errorf("%+v %v", d, err)
	}
	_, err = c.Uploader(f.ctx, "shop", "a b")
	want(t, "no ID", err, file.ErrInvalid)
	_, err = c.File(f.ctx, file.ID{App: "shop", Key: "nokey"})
	want(t, "no key", err, file.ErrInvalid)
}
