//go:build integration

package e2e

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	cratev1 "github.com/luminyra/crate/api/gen/go/crate/v1"
	"github.com/luminyra/crate/event"
	cratesdk "github.com/luminyra/crate/sdk/go"
	"github.com/luminyra/hail"
	"github.com/luminyra/seal/pass"
	wardevent "github.com/luminyra/ward/event"
	"github.com/nats-io/nats.go/jetstream"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const machine = "machine_01234567-89ab-7def-8123-456789abcdef"

// unique makes IDs of users that no earlier run against the same bucket had.
func unique(name string) string { return name + "-" + strconv.FormatInt(time.Now().UnixNano(), 36) }

func pngOf(t testing.TB, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		for y := range h {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 99, A: 255}) //nolint:gosec // Any color.
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCrate(t *testing.T) {
	e := start(t)
	ada, bob := unique("ada"), unique("bob")
	adas, bobs := e.token("shop", ada), e.token("shop", bob)
	picture := pngOf(t, 60, 40)

	events, err := e.nc.SubscribeSync(cratesdk.Subjects("", "shop"))
	if err != nil {
		t.Fatal(err)
	}

	t.Run("a user's file", func(t *testing.T) {
		f := e.upload(adas, "avatar", "image/png", picture)
		if f.Uploader != ada || f.Status != "FILE_STATUS_READY" || f.Size != strconv.Itoa(len(picture)) || f.ExpireTime != "" || !strings.HasPrefix(f.Key, ada+"/") {
			t.Errorf("%+v", f)
		}
		got := e.downloads(bobs, []string{f.Key, "nobody/x"}).Downloads
		if len(got) != 1 {
			t.Fatalf("%+v", got)
		}
		code, header, body := fetch(t, got[0].URL)
		if code != http.StatusOK || !bytes.Equal(body, picture) || header.Get("Content-Type") != "image/png" || header.Get("Content-Disposition") != "inline" {
			t.Errorf("%d %v", code, header)
		}
		e.hook.wait(t, "completed shop "+f.Key)
		m, err := events.NextMsg(10 * time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if m.Subject != "crate.events.shop.file.completed" || m.Header.Get(event.HeaderType) != "file.completed" || m.Header.Get(event.HeaderApp) != "shop" ||
			m.Header.Get(event.HeaderUploader) != ada || m.Header.Get("Dove-Id") == "" || m.Header.Get("Dove-Key") != "shop/"+f.Key {
			t.Errorf("%s %v", m.Subject, m.Header)
		}
		for k := range m.Header {
			if strings.HasPrefix(strings.ToLower(k), "writ-") {
				t.Errorf("the event has %s", k)
			}
		}

		// Only its uploader and the backend delete it.
		if a := e.call("DELETE", "/v1/files/"+f.Key, bobs, nil, nil, nil); a.status != http.StatusForbidden || a.reason() != "CRATE_NOT_YOURS" {
			t.Errorf("another deletes: %d %s", a.status, a.body)
		}
		for range 2 {
			if a := e.call("DELETE", "/v1/files/"+f.Key, adas, nil, nil, nil); a.status != http.StatusOK {
				t.Errorf("delete: %d %s", a.status, a.body)
			}
		}
		if got := e.downloads(adas, []string{f.Key}).Downloads; len(got) != 0 {
			t.Error("a deleted file has an address")
		}
		eventually(t, "the file to be removed", func() bool { return !e.stored("shop", f.Key) })
		e.hook.wait(t, "deleted shop "+f.Key+" uploader")
	})

	t.Run("a machine's file in parts", func(t *testing.T) {
		data := append(slices.Clone(picture), make([]byte, 11*mib)...)
		f := e.upload(e.token("shop", machine), "avatar", "image/png", data)
		got := e.downloads(adas, []string{f.Key}).Downloads
		if len(got) != 1 {
			t.Fatal("no address")
		}
		if code, header, body := fetch(t, got[0].URL); code != http.StatusOK || !bytes.Equal(body, data) || header.Get("Content-Type") != "image/png" {
			t.Errorf("%d, %d bytes, %v", code, len(body), header)
		}
		if err := e.shop.Delete(t.Context(), f.Key); err != nil {
			t.Error(err)
		}
		e.hook.wait(t, "deleted shop "+f.Key+" backend")
	})

	t.Run("an abandoned upload in parts", func(t *testing.T) {
		var up uploadJSON
		if a := e.call("POST", "/v1/files/uploads", adas, nil, map[string]any{"purpose": "avatar", "contentType": "image/png", "size": 11 * mib}, &up); a.status != http.StatusOK || up.PartCount != 3 {
			t.Fatalf("%d %s", a.status, a.body)
		}
		data := make([]byte, 11*mib)
		if code := e.send(up.Parts[0], data); code != http.StatusOK {
			t.Fatal(code)
		}
		if a := e.call("POST", "/v1/files/"+up.File.Key+":complete", adas, nil, map[string]any{}, nil); a.status != http.StatusBadRequest && a.status != http.StatusPreconditionFailed || a.reason() != "CRATE_NOT_UPLOADED" {
			t.Errorf("complete without all parts: %d %s", a.status, a.body)
		}
		if a := e.call("DELETE", "/v1/files/"+up.File.Key, adas, nil, nil, nil); a.status != http.StatusOK {
			t.Fatalf("%d %s", a.status, a.body)
		}
		// Its parts go too: the storage takes no more of them.
		eventually(t, "the upload to be aborted", func() bool { return e.send(up.Parts[1], data) >= 400 })
	})

	t.Run("refusals", func(t *testing.T) {
		create := func(token string, body map[string]any) answer {
			return e.call("POST", "/v1/files/uploads", token, nil, body, nil)
		}
		for name, c := range map[string]struct {
			got    answer
			status int
			reason string
		}{
			"no token":          {create("", map[string]any{}), 401, ""},
			"another service":   {create(e.token("other", ada), map[string]any{}), 401, ""},
			"unknown key":       {create("crate_sk_nonsense", map[string]any{}), 401, "CRATE_UNAUTHENTICATED"},
			"a backend's key":   {create(shopKey, map[string]any{"purpose": "avatar"}), 403, "CRATE_FORBIDDEN"},
			"no purpose":        {create(adas, map[string]any{"contentType": "image/png", "size": 1}), 400, "CRATE_UNKNOWN_PURPOSE"},
			"SVG":               {create(adas, map[string]any{"purpose": "avatar", "contentType": "image/svg+xml", "size": 1}), 400, "CRATE_TYPE_NOT_ALLOWED"},
			"too large":         {create(adas, map[string]any{"purpose": "avatar", "contentType": "image/png", "size": 21 * mib}), 400, "CRATE_TOO_LARGE"},
			"a machine":         {create(e.token("shop", machine), map[string]any{"purpose": "contract", "contentType": "application/pdf", "size": 1}), 403, "CRATE_PURPOSE_FORBIDDEN"},
			"a page token":      {e.call("GET", "/v1/files?page_token=x", adas, nil, nil, nil), 400, "CRATE_INVALID_ARGUMENT"},
			"a user as backend": {e.call("GET", "/v1/backend/files", adas, nil, nil, nil), 403, "CRATE_FORBIDDEN"},
		} {
			if c.got.status != c.status || c.reason != "" && c.got.reason() != c.reason {
				t.Errorf("%s: %d %s", name, c.got.status, c.got.body)
			}
		}
	})

	t.Run("a limit", func(t *testing.T) {
		token := e.token("shop", unique("eve"))
		var last answer
		for range 21 {
			last = e.call("POST", "/v1/files/uploads", token, nil, map[string]any{"purpose": "avatar", "contentType": "image/png", "size": 1}, nil)
		}
		if last.status != http.StatusTooManyRequests || last.reason() != "CRATE_DAILY_LIMIT" {
			t.Errorf("%d %s", last.status, last.body)
		}
	})

	t.Run("who may download", func(t *testing.T) {
		f := e.upload(adas, "contract", "application/pdf", []byte("%PDF"))
		if got := e.downloads(bobs, []string{f.Key}).Downloads; len(got) != 0 {
			t.Error("another user reads a contract")
		}
		if got := e.downloads(adas, []string{f.Key}).Downloads; len(got) != 1 {
			t.Error("the uploader does not read their own")
		}
		d, err := e.shop.DownloadURL(t.Context(), f.Key)
		if err != nil {
			t.Fatal(err)
		}
		if code, header, body := fetch(t, d.GetUrl()); code != http.StatusOK || string(body) != "%PDF" || header.Get("Content-Disposition") != "attachment" ||
			!strings.HasPrefix(header.Get("Cache-Control"), "private") {
			t.Errorf("%d %v", code, header)
		}
	})

	t.Run("the caller's list", func(t *testing.T) {
		carol := unique("carol")
		token := e.token("shop", carol)
		var keys []string
		for range 3 {
			keys = append(keys, e.upload(token, "avatar", "image/png", picture).Key)
		}
		slices.Reverse(keys)
		var got []string
		for next := ""; ; {
			var page listJSON
			if a := e.call("GET", "/v1/files?page_size=2&page_token="+url.QueryEscape(next), token, nil, nil, &page); a.status != http.StatusOK {
				t.Fatalf("%d %s", a.status, a.body)
			}
			for _, f := range page.Files {
				got = append(got, f.Key)
			}
			if next = page.NextPageToken; next == "" {
				break
			}
		}
		if !slices.Equal(got, keys) {
			t.Errorf("got %v, want %v", got, keys)
		}
	})

	t.Run("metrics and the log", func(t *testing.T) {
		_, _, body := fetch(t, "http://"+e.addrs["internal"].String()+"/metrics")
		for _, want := range []string{"crate_uploads_created", "crate_uploads_refused", "crate_files_completed", "crate_files_stored", "crate_files_deleted", `reason="CRATE_DAILY_LIMIT"`} {
			if !strings.Contains(string(body), want) {
				t.Errorf("no metric %s", want)
			}
		}
		// Neither who uploads nor which file is a label.
		if strings.Contains(string(body), ada) {
			t.Error("a metric names a user")
		}
		// Refusals are no errors of crate's.
		if strings.Contains(e.log.String(), `"level":"ERROR"`) {
			t.Error("the log has an error")
		}
		for _, secret := range []string{"X-Amz-Signature", e.s3Secret, shopKey, adas} {
			if strings.Contains(e.log.String(), secret) {
				t.Errorf("the log tells %.12s...", secret)
			}
		}
	})
}

func TestBackend(t *testing.T) {
	e := start(t)
	ctx, ada := t.Context(), unique("ada")
	large := bytes.Repeat([]byte("large file "), 11*mib/11)
	for name, c := range map[string]struct {
		upload cratesdk.Upload
		data   []byte
	}{
		"for a user": {cratesdk.Upload{Uploader: ada, Purpose: "contract", ContentType: "application/pdf", Name: "合同.pdf"}, []byte("%PDF-1.7")},
		"in parts":   {cratesdk.Upload{Uploader: ada, Purpose: "contract", ContentType: "application/pdf"}, large},
		"of the app": {cratesdk.Upload{Purpose: "contract", ContentType: "application/pdf"}, []byte("%PDF")},
	} {
		f, err := e.shop.Upload(ctx, c.upload, bytes.NewReader(c.data))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want := c.upload.Uploader
		if want == "" {
			want = cratesdk.Backend
		}
		if f.GetUploader() != want || f.GetStatus() != cratev1.FileStatus_FILE_STATUS_READY || f.GetName() != c.upload.Name {
			t.Errorf("%s: %v", name, f)
		}
		d, err := e.shop.DownloadURL(ctx, f.GetKey())
		if err != nil {
			t.Fatal(err)
		}
		if code, _, body := fetch(t, d.GetUrl()); code != http.StatusOK || !bytes.Equal(body, c.data) {
			t.Errorf("%s: %d, %d bytes of %d", name, code, len(body), len(c.data))
		}
	}
	count := func(o cratesdk.ListOptions) (n int) {
		t.Helper()
		for _, err := range e.shop.List(ctx, o) {
			if err != nil {
				t.Fatal(err)
			}
			n++
		}
		return n
	}
	if n := count(cratesdk.ListOptions{Uploader: ada}); n != 2 {
		t.Errorf("ada has %d files", n)
	}
	if n := count(cratesdk.ListOptions{}); n != 3 {
		t.Errorf("the app has %d files", n)
	}
	if n := count(cratesdk.ListOptions{Purpose: "avatar"}); n != 0 {
		t.Errorf("%d avatars", n)
	}
	if n, size, err := e.shop.Usage(ctx, ada); err != nil || n != 2 || size != int64(len(large)+8) {
		t.Errorf("usage %d %d %v", n, size, err)
	}
	if n, size, err := e.shop.Usage(ctx, ""); err != nil || n != 3 || size != int64(len(large)+12) {
		t.Errorf("usage of the app %d %d %v", n, size, err)
	}
	if _, err := e.shop.DownloadURL(ctx, ada+"/none"); err != cratesdk.ErrNoFile { //nolint:errorlint // It is returned as it is.
		t.Error(err)
	}
	if _, err := e.shop.File(ctx, ada+"/none"); status.Code(err) != codes.NotFound {
		t.Error(err)
	}

	// The backend opens an upload that the user's browser sends and completes.
	up, err := e.shop.Files.CreateUpload(ctx, &cratev1.BackendServiceCreateUploadRequest{Uploader: ada, Purpose: "avatar", ContentType: "image/png", Size: 3})
	if err != nil {
		t.Fatal(err)
	}
	key, part := up.GetFile().GetKey(), up.GetParts()[0]
	if code := e.send(partJSON{Method: part.GetMethod(), URL: part.GetUrl(), Headers: part.GetHeaders(), Size: "3"}, []byte("png")); code != http.StatusOK {
		t.Fatal(code)
	}
	if a := e.call("POST", "/v1/files/"+key+":complete", e.token("shop", ada), nil, map[string]any{}, nil); a.status != http.StatusOK {
		t.Errorf("%d %s", a.status, a.body)
	}
}

// Two apps that share ward's pool of users: the same person, in both, and yet
// nothing of one app reaches the other.
func TestAppsApart(t *testing.T) {
	e := start(t)
	ctx, ada := t.Context(), unique("ada")
	inShop, inBlog := e.token("shop", ada), e.token("blog", ada)
	blogs, err := e.nc.SubscribeSync(cratesdk.Subjects("", "blog"))
	if err != nil {
		t.Fatal(err)
	}
	f := e.upload(inShop, "avatar", "image/png", pngOf(t, 2, 2))
	e.hook.wait(t, "completed shop "+f.Key)

	if got := e.downloads(inBlog, []string{f.Key}).Downloads; len(got) != 0 {
		t.Error("blog's token reads shop's file")
	}
	var page listJSON
	if a := e.call("GET", "/v1/files", inBlog, nil, nil, &page); a.status != http.StatusOK || len(page.Files) != 0 {
		t.Errorf("blog's token lists %+v", page)
	}
	if a := e.call("POST", "/v1/files/"+f.Key+":complete", inBlog, nil, map[string]any{}, nil); a.reason() != "CRATE_NOT_FOUND" {
		t.Errorf("complete: %d %s", a.status, a.body)
	}
	if a := e.call("POST", "/v1/files/"+f.Key+":partAddresses", inBlog, nil, map[string]any{"numbers": []int{1}}, nil); a.reason() != "CRATE_NOT_FOUND" {
		t.Errorf("part addresses: %d %s", a.status, a.body)
	}
	if a := e.call("DELETE", "/v1/files/"+f.Key, inBlog, nil, nil, nil); a.status != http.StatusOK {
		t.Errorf("delete: %d %s", a.status, a.body)
	}
	if _, err := e.blog.File(ctx, f.Key); status.Code(err) != codes.NotFound {
		t.Errorf("blog's key looks it up: %v", err)
	}
	if found, err := e.blog.DownloadURLs(ctx, []string{f.Key}); err != nil || len(found) != 0 {
		t.Errorf("blog's key: %v, %v", found, err)
	}
	if err := e.blog.Delete(ctx, f.Key); err != nil {
		t.Error(err)
	}
	for _, o := range []cratesdk.ListOptions{{}, {Uploader: ada}} {
		for x, err := range e.blog.List(ctx, o) {
			t.Errorf("blog's key lists %v, %v", x, err)
		}
	}
	if n, size, err := e.blog.Usage(ctx, ada); err != nil || n != 0 || size != 0 {
		t.Errorf("blog counts %d files, %d bytes, %v", n, size, err)
	}
	if got, err := e.shop.File(ctx, f.Key); err != nil || got.GetKey() != f.Key {
		t.Fatalf("shop's file is gone: %v", err)
	}
	// A purpose of shop is none of blog's.
	if a := e.call("POST", "/v1/files/uploads", inBlog, nil, map[string]any{"purpose": "contract", "contentType": "application/pdf", "size": 1}, nil); a.reason() != "CRATE_UNKNOWN_PURPOSE" {
		t.Errorf("%d %s", a.status, a.body)
	}

	// blog deletes the person from itself alone.
	g := e.upload(inBlog, "avatar", "image/png", pngOf(t, 2, 2))
	e.wardDeletes(wardevent.UserDeleted, "blog", ada)
	eventually(t, "blog's file to be removed", func() bool { return !e.stored("blog", g.Key) })
	if !e.stored("shop", f.Key) {
		t.Error("shop's file went with blog's user")
	}
	if n, _, err := e.shop.Usage(ctx, ada); err != nil || n != 1 {
		t.Errorf("shop counts %d files, %v", n, err)
	}
	// blog's events tell of blog's file alone, and its files reach no webhook of
	// shop's.
	for range 2 {
		m, err := blogs.NextMsg(10 * time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := event.Decode[event.FileCompletedData]("", m.Data); err != nil || got.Data.AppID != "blog" || got.Data.Key != g.Key {
			t.Errorf("%+v, %v", got, err)
		}
	}
	e.hook.mu.Lock()
	defer e.hook.mu.Unlock()
	if slices.ContainsFunc(e.hook.events, func(s string) bool { return strings.Contains(s, " blog ") }) {
		t.Errorf("shop's webhook: %v", e.hook.events)
	}
}

// wardDeletes publishes that ward deleted a user or machine, in its stream.
func (e *env) wardDeletes(typ wardevent.Type, app, id string) {
	e.t.Helper()
	ctx := e.t.Context()
	if _, err := e.js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{Name: "WARD_EVENTS", Subjects: []string{"ward.events.>"}}); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.js.Publish(ctx, wardevent.Subject("", app, typ), deletion(e.t, typ, app, id)); err != nil {
		e.t.Fatal(err)
	}
}

func deletion(t testing.TB, typ wardevent.Type, app, id string) []byte {
	t.Helper()
	var data any = wardevent.UserData{AppID: app, User: wardevent.User{UserID: id}}
	if typ == wardevent.MachineDeleted {
		data = wardevent.MachineData{AppID: app, Machine: wardevent.Machine{MachineID: id}}
	}
	if typ == wardevent.AppDeleted {
		data = wardevent.AppData{AppID: app}
	}
	b, err := json.Marshal(wardevent.Message[any]{Type: typ, Timestamp: time.Now(), Data: data})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A database restored from a backup of before a user was deleted has their
// files again, and ward does not tell of it twice: once crate's consumers of
// ward's stream are deleted, crate hears it all again, as the README says.
func TestDeletedByWardAfterRestore(t *testing.T) {
	e := start(t)
	ctx, ada := t.Context(), unique("ada")
	before := e.upload(e.token("shop", ada), "avatar", "image/png", pngOf(t, 2, 2))
	e.wardDeletes(wardevent.UserDeleted, "shop", ada)
	eventually(t, "the avatar to be removed", func() bool { return !e.stored("shop", before.Key) })

	db, err := sql.Open("pgx", e.database)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, "UPDATE uploaders SET closed = false WHERE uploader = $1", ada); err != nil {
		t.Fatal(err)
	}
	after := e.upload(e.token("shop", ada), "avatar", "image/png", pngOf(t, 2, 2))
	stream, err := e.js.Stream(ctx, "WARD_EVENTS")
	if err != nil {
		t.Fatal(err)
	}
	for name := range stream.ConsumerNames(ctx).Name() {
		if err := stream.DeleteConsumer(ctx, name); err != nil {
			t.Fatal(err)
		}
		t.Log("deleted the consumer", name)
	}
	eventually(t, "the restored avatar to be removed", func() bool { return !e.stored("shop", after.Key) })
}

func TestDeletedByWard(t *testing.T) {
	e := start(t)
	ctx, ada, bob := t.Context(), unique("ada"), unique("bob")
	robot := "machine_" + unique("robot")
	avatar, contract := e.upload(e.token("shop", ada), "avatar", "image/png", pngOf(t, 2, 2)), e.upload(e.token("shop", ada), "contract", "application/pdf", []byte("%PDF"))
	robots, bobs := e.upload(e.token("shop", robot), "avatar", "image/png", pngOf(t, 2, 2)), e.upload(e.token("shop", bob), "avatar", "image/png", pngOf(t, 2, 2))

	e.wardDeletes(wardevent.UserDeleted, "shop", ada)
	e.hook.wait(t, "deleted shop "+avatar.Key+" uploader_deleted")
	eventually(t, "ada's avatar to be removed", func() bool { return !e.stored("shop", avatar.Key) })
	if d, err := e.shop.DownloadURL(ctx, contract.Key); err != nil {
		t.Errorf("the contract outlives its uploader: %v", err)
	} else if code, _, _ := fetch(t, d.GetUrl()); code != http.StatusOK {
		t.Errorf("the contract: %d", code)
	}
	if a := e.call("POST", "/v1/files/uploads", e.token("shop", ada), nil, map[string]any{"purpose": "avatar", "contentType": "image/png", "size": 1}, nil); a.reason() != "CRATE_UPLOADER_DELETED" {
		t.Errorf("a deleted user uploads: %d %s", a.status, a.body)
	}
	e.wardDeletes(wardevent.MachineDeleted, "shop", robot)
	eventually(t, "the machine's avatar to be removed", func() bool { return !e.stored("shop", robots.Key) })

	// By webhook, with a secret that is changed while crate runs.
	post := func(secret hail.Secret) int {
		t.Helper()
		b, at := deletion(t, wardevent.UserDeleted, "shop", bob), time.Now()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+e.addrs["internal"].String()+"/hooks/ward", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(hail.HeaderID, "m1")
		req.Header.Set(hail.HeaderTimestamp, strconv.FormatInt(at.Unix(), 10))
		req.Header.Set(hail.HeaderSignature, hail.Sign("m1", at, b, secret))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	next := hail.NewSecret()
	if code := post(next); code != http.StatusUnauthorized {
		t.Errorf("an unknown secret: %d", code)
	}
	config, err := os.ReadFile(e.config)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(config), e.wardHook.Encode(), next.Encode(), 1)
	if err := os.WriteFile(e.config, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the new secret", func() bool { return post(next) == http.StatusNoContent })
	if code := post(e.wardHook); code != http.StatusUnauthorized {
		t.Errorf("the old secret: %d", code)
	}
	eventually(t, "bob's avatar to be removed", func() bool { return !e.stored("shop", bobs.Key) })
	// Any other change waits for a restart, and is told of.
	if err := os.WriteFile(e.config, []byte(strings.Replace(changed, `level = "debug"`, `level = "info"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the change to be told of", func() bool { return strings.Contains(e.log.String(), "takes effect after a restart") })
}

// Everything of an app goes that ward deleted, the files that outlive their
// uploader too, and nothing of another app.
func TestAppDeletedByWard(t *testing.T) {
	e := start(t)
	ctx, ada := t.Context(), unique("ada")
	db, err := sql.Open("pgx", e.database)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	left := func(app string) map[string]int {
		t.Helper()
		out := map[string]int{}
		for _, table := range []string{"apps", "app_keys", "app_webhooks", "files", "uploaders", "purpose_totals", "upload_days"} {
			if n := count("SELECT count(*) FROM "+table+" WHERE app_id = $1", app); n > 0 {
				out[table] = n
			}
		}
		return out
	}
	if n := count("SELECT count(*) FROM information_schema.columns WHERE table_schema = current_schema() AND column_name = 'app_id'"); n != 7 {
		t.Errorf("%d tables are of an app; this test knows 7", n)
	}
	avatar, contract := e.upload(e.token("shop", ada), "avatar", "image/png", pngOf(t, 2, 2)), e.upload(e.token("shop", ada), "contract", "application/pdf", []byte("%PDF"))
	kept, err := e.blog.Upload(ctx, cratesdk.Upload{Uploader: ada, Purpose: "avatar", ContentType: "image/png", Size: int64(len(pngOf(t, 2, 2)))}, bytes.NewReader(pngOf(t, 2, 2)))
	if err != nil {
		t.Fatal(err)
	}
	other := left("blog")

	// ward still has the app: nothing goes.
	e.wardDeletes(wardevent.AppDeleted, "shop", "")
	eventually(t, "crate to ask ward", func() bool { return strings.Contains(e.log.String(), "ward still has the app shop") })
	if n := left("shop"); n["apps"] != 1 || n["files"] != 2 || !e.stored("shop", avatar.Key) {
		t.Fatalf("what ward still has: %v", n)
	}
	e.ward.delete("shop")
	eventually(t, "the files to be removed from the storage", func() bool { return !e.stored("shop", avatar.Key) && !e.stored("shop", contract.Key) })
	// The rows of files stay while an address to upload to may still work.
	eventually(t, "all else to go", func() bool {
		n := left("shop")
		delete(n, "files")
		return len(n) == 0 && count("SELECT count(*) FROM files WHERE app_id = 'shop' AND status <> 'deleted'") == 0
	})
	if a := e.call("GET", "/v1/files", e.token("shop", ada), nil, nil, nil); a.status == http.StatusOK {
		t.Errorf("a user of the deleted app: %d %s", a.status, a.body)
	}
	if n := left("blog"); !maps.Equal(n, other) || !e.stored("blog", kept.Key) {
		t.Errorf("another app has %v, of %v", n, other)
	}
	if n := count("SELECT count(*) FROM crate_audit WHERE stream = 'shop' AND action = 'app.delete' AND actor_id = 'ward'"); n != 1 {
		t.Errorf("%d records of it", n)
	}
}

// Behind quay, the caller is the one that it signed.
func TestGateway(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	e := start(t)
	config, err := os.ReadFile(e.config)
	if err != nil {
		t.Fatal(err)
	}
	// A second crate, with the gateway's secret.
	config = bytes.Replace(config, []byte("[ward.events]"), fmt.Appendf(nil, "gateway_secrets = [%q]\n[ward.events]", base64.StdEncoding.EncodeToString(secret)), 1)
	if err := os.WriteFile(e.config, config, 0o600); err != nil {
		t.Fatal(err)
	}
	e.run()
	signer, err := pass.NewSigner(pass.SignerConfig{Secret: secret})
	if err != nil {
		t.Fatal(err)
	}
	h := http.Header{}
	if err := signer.Write(pass.HeaderCarrier(h), pass.Identity{Issuer: issuer, Subject: "ada", App: "shop", AuthMethod: "jwt"}); err != nil {
		t.Fatal(err)
	}
	if a := e.call("GET", "/v1/files", "", h, nil, nil); a.status != http.StatusOK {
		t.Errorf("signed: %d %s", a.status, a.body)
	}
	h.Set(pass.HeaderSubject, "mallory")
	if a := e.call("GET", "/v1/files", "", h, nil, nil); a.status != http.StatusUnauthorized {
		t.Errorf("forged: %d %s", a.status, a.body)
	}
}

// The variants of a picture come from the imgproxy that CRATE_TEST_IMGPROXY_URL,
// _KEY and _SALT name, which must read the bucket of CRATE_TEST_S3_ENDPOINT.
func TestVariants(t *testing.T) {
	if os.Getenv("CRATE_TEST_IMGPROXY_URL") == "" {
		t.Skip("set CRATE_TEST_IMGPROXY_URL, _KEY and _SALT, and CRATE_TEST_S3_ENDPOINT")
	}
	e := start(t)
	token := e.token("shop", unique("ada"))
	f := e.upload(token, "avatar", "image/png", pngOf(t, 60, 40))
	got := e.downloads(token, []string{f.Key}, "thumb", "small").Downloads
	if len(got) != 1 || len(got[0].VariantUrls) != 2 {
		t.Fatalf("%+v", got)
	}
	thumb := got[0].VariantUrls["thumb"]
	code, header, body := fetch(t, thumb)
	if code != http.StatusOK || header.Get("Content-Type") != "image/webp" || !bytes.HasPrefix(body, []byte("RIFF")) {
		t.Fatalf("thumb: %d %v %.200s", code, header, body)
	}
	t.Logf("Cache-Control of a variant: %s, expires in %v", header.Get("Cache-Control"), time.Until(got[0].ExpireTime))
	code, header, body = fetch(t, got[0].VariantUrls["small"])
	if code != http.StatusOK || header.Get("Content-Type") != "image/png" {
		t.Fatalf("small: %d %v", code, header)
	}
	if img, err := png.DecodeConfig(bytes.NewReader(body)); err != nil || img.Width != 30 || img.Height != 20 {
		t.Errorf("small is %dx%d, %v", img.Width, img.Height, err)
	}
	// Nobody changes the transformation.
	if code, _, _ := fetch(t, strings.Replace(thumb, "rs:fill:20:20", "rs:fill:2000:2000", 1)); code != http.StatusForbidden {
		t.Errorf("a changed address: %d", code)
	}
	if err := e.shop.Delete(context.Background(), f.Key); err != nil {
		t.Error(err)
	}
}
