//go:build integration

package e2e

import (
	"database/sql"
	"strings"
	"testing"
	"time"
)

// Apps with IDs as ward makes them: it deleted one, and has the other.
const (
	lostApp = "0198c0de-0000-7000-8000-000000000001"
	keptApp = "0198c0de-0000-7000-8000-000000000002"
)

// An app that ward deleted while crate did not hear of it goes all the same, for the
// same reason in the audit, and so does what a removal that was cut short left.
// Nothing goes that ward has, or while ward does not answer.
func TestSweep(t *testing.T) {
	e := start(t)
	db, err := sql.Open("pgx", e.database)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM "+query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, app := range []string{lostApp, keptApp} {
		exec("INSERT INTO apps SELECT (jsonb_populate_record(a, jsonb_build_object('app_id', $1::text))).* FROM apps a WHERE app_id = $2", app, "blog")
		exec("INSERT INTO uploaders (app_id, uploader, day) VALUES ($1, 'ada', now())", app)
	}
	of := func(app string) int {
		t.Helper()
		return count("apps WHERE app_id = $1", app) + count("uploaders WHERE app_id = $1", app)
	}
	e.sweep = 10 * time.Millisecond
	e.ward.stop(true)
	e.run()
	time.Sleep(time.Second) // a hundred checks
	if n := of(lostApp); n != 2 {
		t.Fatalf("while ward is away: %d rows are left", n)
	}
	e.ward.stop(false)
	eventually(t, "the deleted app to go", func() bool { return of(lostApp) == 0 })
	if n := of(keptApp); n != 2 || count("apps WHERE app_id = $1", "blog") != 1 {
		t.Errorf("an app that ward has: %d rows are left", n)
	}
	if n := count("crate_audit WHERE stream = $1 AND action = 'app.delete' AND actor_id = 'ward'", lostApp); n != 1 {
		t.Errorf("%d records of it", n)
	}

	eventually(t, "the removal to end", func() bool {
		return strings.Contains(e.log.String(), "removed what was kept of an app that ward deleted")
	})
	// As when a removal ended with the process, after the app and before all else.
	exec("INSERT INTO uploaders (app_id, uploader, day) VALUES ($1, 'ada', now())", lostApp)
	e.run()
	eventually(t, "the rest of the deleted app to go", func() bool { return of(lostApp) == 0 })
}
