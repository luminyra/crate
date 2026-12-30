package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/luminyra/conf/stored"
	"github.com/luminyra/crate/internal/application/settings"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/ward/sdk/go/apps"
)

// Settings implements settings.Store.
type Settings struct{ *Store }

var _ settings.Store = Settings{}

// Settings keeps what operators set up.
func (s *Store) Settings() Settings { return Settings{s} }

// Tx implements settings.Store.
func (s Settings) Tx(ctx context.Context, fn func(ctx context.Context) error) error {
	return s.db.Tx(ctx, fn)
}

// Touch implements settings.Store.
func (s Settings) Touch(ctx context.Context) (int64, error) {
	return value[int64](ctx, s.Store, "UPDATE settings_revision SET revision = revision + 1 RETURNING revision")
}

// Revision implements settings.Store.
func (s Settings) Revision(ctx context.Context) (int64, error) {
	return value[int64](ctx, s.Store, "SELECT revision FROM settings_revision")
}

// Everything implements settings.Store.
func (s Settings) Everything(ctx context.Context) (settings.Everything, error) {
	var out settings.Everything
	err := s.db.TxWith(ctx, sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(ctx context.Context) error {
		var err error
		if out.Apps, err = s.Apps(ctx); err != nil {
			return err
		}
		if out.Keys, err = rows(ctx, s.Store, scanKey, "SELECT "+keyColumns+" FROM app_keys"); err != nil {
			return err
		}
		out.Webhooks, err = rows(ctx, s.Store, scanWebhook, "SELECT "+webhookColumns+" FROM app_webhooks")
		return err
	})
	return out, err
}

// rows reads every row with scan.
func rows[T any](ctx context.Context, s *Store, scan func(*sql.Rows) (T, error), stmt string, args ...any) ([]T, error) {
	found, err := s.db.Conn(ctx).QueryContext(ctx, stmt, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = found.Close() }()
	var out []T
	for found.Next() {
		v, err := scan(found)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, found.Err()
}

// one returns the only row there may be, or missing.
func one[T any](missing error, found []T, err error) (T, error) {
	var none T
	switch {
	case err != nil:
		return none, err
	case len(found) == 0:
		return none, missing
	}
	return found[0], nil
}

func value[T any](ctx context.Context, s *Store, stmt string, args ...any) (T, error) {
	var v T
	err := s.db.Conn(ctx).QueryRowContext(ctx, stmt, args...).Scan(&v)
	return v, err
}

// exec runs a statement and returns how many rows it changed.
func (s Settings) exec(ctx context.Context, stmt string, args ...any) (int64, error) {
	res, err := s.db.Conn(ctx).ExecContext(ctx, stmt, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// rulesJSON is the settings column of apps.
type rulesJSON struct {
	Purposes []purposeJSON `json:"purposes,omitempty"`
	Limits   limitsJSON    `json:"limits"`
}

type limitsJSON struct {
	DailyUploads int64 `json:"daily_uploads"`
	DailyBytes   int64 `json:"daily_bytes"`
}

type purposeJSON struct {
	Name             string           `json:"name"`
	Users            bool             `json:"users,omitempty"`
	Machines         bool             `json:"machines,omitempty"`
	Downloads        file.Access      `json:"downloads"`
	Types            map[string]int64 `json:"types"`
	RetentionSeconds int64            `json:"retention_seconds,omitempty"`
	KeepDeleted      bool             `json:"keep_deleted,omitempty"`
	Variants         []variantJSON    `json:"variants,omitempty"`
	Bucket           string           `json:"bucket,omitempty"`
	Closed           bool             `json:"closed,omitempty"`
}

type variantJSON struct {
	Name    string `json:"name"`
	Resize  string `json:"resize"`
	Width   int    `json:"width,omitempty"`
	Height  int    `json:"height,omitempty"`
	Format  string `json:"format"`
	Quality int    `json:"quality,omitempty"`
}

const appColumns = "app_id, enabled, settings, private, ward_key, ward_key_hint, revision, created_at, updated_at"

// scanApp reads an app. What cannot be used of it is its Problem, and no error:
// the other apps go on.
func scanApp(r *sql.Rows) (settings.App, error) {
	var a settings.App
	var raw, private []byte
	if err := r.Scan(&a.ID, &a.Enabled, &raw, &private, &a.WardKey, &a.WardKeyHint, &a.Revision, &a.CreateTime, &a.UpdateTime); err != nil {
		return a, err
	}
	a.CreateTime, a.UpdateTime = a.CreateTime.UTC(), a.UpdateTime.UTC()
	if json.Unmarshal(private, &a.Private) != nil || a.Private == nil {
		a.Private = nil // of which every purpose may be one.
	}
	var x rulesJSON
	if err := json.Unmarshal(raw, &x); err != nil {
		a.Problem = fmt.Errorf("%w: %w", settings.ErrUnreadable, err)
		return a, nil
	}
	rules := settings.Rules{Limits: file.Limits{Uploads: x.Limits.DailyUploads, Bytes: x.Limits.DailyBytes}}
	for _, p := range x.Purposes {
		purpose := file.Purpose{
			Name: p.Name, Uploaders: file.Uploaders{Users: p.Users, Machines: p.Machines}, Downloads: p.Downloads, Types: p.Types,
			Retention: time.Duration(p.RetentionSeconds) * time.Second, KeepDeleted: p.KeepDeleted, Bucket: p.Bucket, Closed: p.Closed,
		}
		for _, v := range p.Variants {
			purpose.Variants = append(purpose.Variants, file.Variant(v))
		}
		rules.Purposes = append(rules.Purposes, purpose)
	}
	a.Rules, a.Problem = rules.Checked()
	return a, nil
}

// encodedRules returns the settings and private columns of an app.
func encodedRules(a settings.App) (rules, private string, err error) {
	r := a.Rules
	x := rulesJSON{Limits: limitsJSON{r.Limits.Uploads, r.Limits.Bytes}}
	for _, p := range r.Purposes {
		purpose := purposeJSON{
			Name: p.Name, Users: p.Uploaders.Users, Machines: p.Uploaders.Machines, Downloads: p.Downloads, Types: p.Types,
			RetentionSeconds: int64(p.Retention / time.Second), KeepDeleted: p.KeepDeleted, Bucket: p.Bucket, Closed: p.Closed,
		}
		for _, v := range p.Variants {
			purpose.Variants = append(purpose.Variants, variantJSON(v))
		}
		x.Purposes = append(x.Purposes, purpose)
	}
	raw, err := json.Marshal(x)
	if err != nil {
		return "", "", err
	}
	names, err := json.Marshal(a.Private)
	return string(raw), string(names), err
}

// Apps implements settings.Store.
func (s Settings) Apps(ctx context.Context) ([]settings.App, error) {
	return rows(ctx, s.Store, scanApp, "SELECT "+appColumns+" FROM apps ORDER BY app_id")
}

// Hold implements settings.Store.
func (s Settings) Hold(ctx context.Context, id string) (settings.App, error) {
	found, err := rows(ctx, s.Store, scanApp, "SELECT "+appColumns+" FROM apps WHERE app_id = $1 FOR UPDATE", id)
	return one(file.ErrUnknownApp, found, err)
}

// App implements settings.Store.
func (s Settings) App(ctx context.Context, id string) (settings.App, error) {
	found, err := rows(ctx, s.Store, scanApp, "SELECT "+appColumns+" FROM apps WHERE app_id = $1", id)
	return one(file.ErrUnknownApp, found, err)
}

// AddApp implements settings.Store.
func (s Settings) AddApp(ctx context.Context, a settings.App) error {
	raw, private, err := encodedRules(a)
	if err != nil {
		return err
	}
	_, err = s.exec(ctx, "INSERT INTO apps ("+appColumns+") VALUES ($1, $2, $3::jsonb, $4::jsonb, $5, $6, $7, $8, $9)",
		a.ID, a.Enabled, raw, private, a.WardKey, a.WardKeyHint, a.Revision, a.CreateTime, a.UpdateTime)
	return err
}

// SaveApp implements settings.Store.
func (s Settings) SaveApp(ctx context.Context, a settings.App) error {
	raw, private, err := encodedRules(a)
	if err != nil {
		return err
	}
	_, err = s.exec(ctx, "UPDATE apps SET enabled = $2, settings = $3::jsonb, private = $4::jsonb, ward_key = $5, ward_key_hint = $6, revision = $7, updated_at = $8 WHERE app_id = $1",
		a.ID, a.Enabled, raw, private, a.WardKey, a.WardKeyHint, a.Revision, a.UpdateTime)
	return err
}

// DeleteApp implements settings.Store. Its keys and webhook go with it.
func (s Settings) DeleteApp(ctx context.Context, id string) error {
	_, err := s.exec(ctx, "DELETE FROM apps WHERE app_id = $1", id)
	return err
}

// AppUsed implements settings.Store. Whoever had a file has a row of counters.
func (s Settings) AppUsed(ctx context.Context, id string) (bool, error) {
	return value[bool](ctx, s.Store, "SELECT EXISTS (SELECT 1 FROM uploaders WHERE app_id = $1) OR EXISTS (SELECT 1 FROM files WHERE app_id = $1)", id)
}

// EmptyApp implements settings.Store. The rows of files stay until the clean-up
// has removed what the storage has of them.
func (s Settings) EmptyApp(ctx context.Context, id string, now time.Time, limit int) (int, error) {
	n, err := s.exec(ctx, `UPDATE files SET status = 'deleted', deleted_at = $2, due_at = $2, version = version + 1
		WHERE app_id = $1 AND status <> 'deleted' AND key = ANY (ARRAY(SELECT key FROM files WHERE app_id = $1 AND status <> 'deleted' LIMIT $3 FOR UPDATE))`, id, now, limit)
	if err != nil || n > 0 {
		return int(n), err
	}
	for _, table := range []string{"uploaders", "purpose_totals", "upload_days"} {
		//nolint:gosec // table is one of three constants
		n, err := s.exec(ctx, "DELETE FROM "+table+" WHERE ctid = ANY (ARRAY(SELECT ctid FROM "+table+" WHERE app_id = $1 LIMIT $2))", id, limit)
		if err != nil || n > 0 {
			return int(n), err
		}
	}
	return 0, nil
}

// PurposesUsed implements settings.Store. It steps through the index of files by
// purpose, of which there are few, rather than reading every file.
func (s Settings) PurposesUsed(ctx context.Context, app string) ([]string, error) {
	return rows(ctx, s.Store, func(r *sql.Rows) (string, error) {
		var name string
		err := r.Scan(&name)
		return name, err
	}, `WITH RECURSIVE p AS (
			(SELECT purpose FROM files WHERE app_id = $1 ORDER BY purpose LIMIT 1)
			UNION ALL SELECT (SELECT f.purpose FROM files f WHERE f.app_id = $1 AND f.purpose > p.purpose ORDER BY f.purpose LIMIT 1) FROM p WHERE p.purpose IS NOT NULL)
		SELECT purpose FROM p WHERE purpose IS NOT NULL AND EXISTS (SELECT 1 FROM files f WHERE f.app_id = $1 AND f.purpose = p.purpose AND f.status <> 'deleted') ORDER BY purpose`, app)
}

const keyColumns = "id, app_id, name, digest, hint, created_at, created_by"

func scanKey(r *sql.Rows) (settings.Key, error) {
	var k settings.Key
	err := r.Scan(&k.ID, &k.App, &k.Name, &k.Digest, &k.Hint, &k.CreateTime, &k.CreatedBy)
	k.CreateTime = k.CreateTime.UTC()
	return k, err
}

// Keys implements settings.Store.
func (s Settings) Keys(ctx context.Context, app string) ([]settings.Key, error) {
	return rows(ctx, s.Store, scanKey, "SELECT "+keyColumns+" FROM app_keys WHERE app_id = $1 ORDER BY created_at, id", app)
}

// AddKey implements settings.Store.
func (s Settings) AddKey(ctx context.Context, k settings.Key) error {
	_, err := s.exec(ctx, "INSERT INTO app_keys ("+keyColumns+") VALUES ($1, $2, $3, $4, $5, $6, $7)", k.ID, k.App, k.Name, k.Digest, k.Hint, k.CreateTime, k.CreatedBy)
	return err
}

// DeleteKey implements settings.Store.
func (s Settings) DeleteKey(ctx context.Context, app, id string) (settings.Key, error) {
	found, err := rows(ctx, s.Store, scanKey, "DELETE FROM app_keys WHERE app_id = $1 AND id = $2 RETURNING "+keyColumns, app, id)
	return one(file.ErrUnknownKey, found, err)
}

const webhookColumns = "app_id, enabled, settings, secrets, hints, revision, updated_at"

// scanWebhook reads a webhook, with a Problem when it cannot be used.
func scanWebhook(r *sql.Rows) (settings.Webhook, error) {
	var w settings.Webhook
	var plain, hints []byte
	if err := r.Scan(&w.App, &w.Enabled, &plain, &w.Sealed, &hints, &w.Revision, &w.UpdateTime); err != nil {
		return w, err
	}
	w.UpdateTime = w.UpdateTime.UTC()
	if err := errors.Join(json.Unmarshal(plain, &w.Plain), json.Unmarshal(hints, &w.Hints)); err != nil {
		w.Problem = fmt.Errorf("%w: %w", settings.ErrUnreadable, err)
	}
	return w, nil
}

// object is the JSONB of a map.
func object(m map[string]string) (string, error) {
	if m == nil {
		return "{}", nil
	}
	raw, err := json.Marshal(m)
	return string(raw), err
}

// Webhook implements settings.Store.
func (s Settings) Webhook(ctx context.Context, app string) (settings.Webhook, error) {
	found, err := rows(ctx, s.Store, scanWebhook, "SELECT "+webhookColumns+" FROM app_webhooks WHERE app_id = $1", app)
	return one(file.ErrNoWebhook, found, err)
}

// PutWebhook implements settings.Store.
func (s Settings) PutWebhook(ctx context.Context, w settings.Webhook) error {
	plain, err := object(w.Plain)
	if err != nil {
		return err
	}
	hints, err := object(w.Hints)
	if err != nil {
		return err
	}
	_, err = s.exec(ctx, "INSERT INTO app_webhooks ("+webhookColumns+`) VALUES ($1, $2, $3::jsonb, $4, $5::jsonb, $6, $7)
		ON CONFLICT (app_id) DO UPDATE SET enabled = excluded.enabled, settings = excluded.settings, secrets = excluded.secrets, hints = excluded.hints,
			revision = excluded.revision, updated_at = excluded.updated_at`, w.App, w.Enabled, plain, w.Sealed, hints, w.Revision, w.UpdateTime)
	return err
}

// DeleteWebhook implements settings.Store.
func (s Settings) DeleteWebhook(ctx context.Context, app string) error {
	_, err := s.exec(ctx, "DELETE FROM app_webhooks WHERE app_id = $1", app)
	return err
}

// Reseal seals every secret again that was not sealed with the current key, so
// that the keys before it can go. It returns how many it sealed again, and how
// many it could not open. Those stay as they are.
func (s Settings) Reseal(ctx context.Context, keys stored.Resealer) (sealed, lost int, err error) {
	again := func(old stored.Values, binding, stmt, app string) error {
		text, stale, err := old.Reseal(keys, binding)
		switch {
		case err != nil:
			lost++     // which the caller reports; the others go on.
			return nil //nolint:nilerr // see above.
		case !stale:
			return nil
		}
		// Only over what was read: somebody may have saved another meanwhile.
		n, err := s.exec(ctx, stmt, app, old.Sealed, text)
		sealed += int(n)
		return err
	}
	list, err := s.Apps(ctx)
	if err != nil {
		return 0, 0, err
	}
	for _, a := range list {
		if err := again(stored.Values{Sealed: a.WardKey}, apps.WardKeyBinding(a.ID), "UPDATE apps SET ward_key = $3 WHERE app_id = $1 AND ward_key = $2", a.ID); err != nil {
			return sealed, lost, err
		}
	}
	hooks, err := rows(ctx, s.Store, scanWebhook, "SELECT "+webhookColumns+" FROM app_webhooks")
	if err != nil {
		return sealed, lost, err
	}
	for _, w := range hooks {
		if err := again(w.Values, w.Binding(), "UPDATE app_webhooks SET secrets = $3 WHERE app_id = $1 AND secrets = $2", w.App); err != nil {
			return sealed, lost, err
		}
	}
	return sealed, lost, nil
}
