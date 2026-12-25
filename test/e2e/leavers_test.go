//go:build integration

package e2e

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/luminyra/crate/internal/crate"
)

// wardOf answers as ward's HTTP side does: key is of app, and only here is
// still there.
func wardOf(t *testing.T, app, key, here string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth2/revoke", func(w http.ResponseWriter, r *http.Request) {
		if r.PostFormValue("client_id") != app || r.PostFormValue("client_secret") != key {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
		}
	})
	mux.HandleFunc("GET /v1/{kind}/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != here {
			w.WriteHeader(http.StatusNotFound)
			reason := map[string]string{"users": "USER_NOT_FOUND", "machines": "MACHINE_NOT_FOUND"}[r.PathValue("kind")]
			_, _ = fmt.Fprintf(w, `{"details":[{"reason":%q,"domain":"ward.luminyra.dev"}]}`, reason)
		}
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// atWard returns the path of the configuration in from, with ward's keys, and
// so ward, at url.
func atWard(t *testing.T, from, url, more string) string {
	t.Helper()
	raw, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	text := regexp.MustCompile(`(?m)^jwks_url = .*$`).ReplaceAllLiteralString(string(raw), `jwks_url = "`+url+`/.well-known/jwks.json"`)
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(text+more), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func wardID(n int) string { return fmt.Sprintf("0193c3b0-0000-7000-8000-%012d", n) }

// ward deleted users and a machine without crate hearing of it, and an operator
// deletes their files while crate runs.
func TestDeleteUsers(t *testing.T) {
	here, gone, agent, handled := wardID(1), wardID(2), "machine_"+wardID(3), wardID(4)
	ward := wardOf(t, "shop", "sk_1", here)
	e := start(t)
	files := map[string]fileJSON{}
	for _, who := range []string{here, gone, agent, handled, "old-name"} {
		files[who] = e.upload(e.token("shop", who), "avatar", "image/png", pngOf(t, 2, 2))
	}
	contract := e.upload(e.token("shop", gone), "contract", "application/pdf", []byte("%PDF-1.7"))
	other := e.upload(e.token("blog", gone), "avatar", "image/png", pngOf(t, 2, 2))
	config := atWard(t, e.config, ward.URL, "\n[ward.secret_keys]\nshop = \"sk_1\"\n")
	run := func(args ...string) (string, error) {
		var out strings.Builder
		err := crate.DeleteUsers(t.Context(), append(args, "-config", config), crate.Options{
			Log: e.log, Lookup: func(string) (string, bool) { return "", false },
		}, &out)
		return out.String(), err
	}

	out, err := run("shop")
	if err != nil || !strings.Contains(out, gone+"  deleted at ward") || !strings.Contains(out, "would delete 1 file") ||
		!strings.Contains(out, "Total: 3 to delete, 1 still at ward, 1 not IDs of ward's.") || !e.stored("shop", files[gone].Key) {
		t.Fatalf("looking: %v\n%s", err, out)
	}
	if out, err = run("shop", handled, "-yes"); err != nil || !strings.Contains(out, "Total: 1 deleted") {
		t.Fatalf("one: %v\n%s", err, out)
	}
	if out, err = run("shop", "-yes"); err != nil || strings.Contains(out, handled) || !strings.Contains(out, "Total: 2 deleted, 1 still at ward") {
		t.Fatalf("the rest: %v\n%s", err, out)
	}
	for who, f := range files {
		stays := who == here || who == "old-name"
		if stays {
			if !e.stored("shop", f.Key) {
				t.Errorf("the file of %s went", who)
			}
			continue
		}
		// The clean-up takes it out of the storage a moment later.
		eventually(t, "the file of "+who+" to go", func() bool { return !e.stored("shop", f.Key) })
	}
	if !e.stored("shop", contract.Key) || !e.stored("blog", other.Key) {
		t.Error("a file that is kept, or another app's, went")
	}
	if a := e.call("POST", "/v1/files/uploads", e.token("shop", gone), nil, map[string]any{"purpose": "avatar", "contentType": "image/png", "size": 1}, nil); a.reason() != "CRATE_UPLOADER_DELETED" {
		t.Errorf("a deleted user uploads: %d %s", a.status, a.body)
	}
	for _, args := range [][]string{{"blog"}, {"nobodys"}, {}} {
		if out, err := run(args...); err == nil {
			t.Errorf("%v: accepted\n%s", args, out)
		}
	}
}
