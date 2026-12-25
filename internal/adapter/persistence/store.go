// Package persistence keeps crate's data in PostgreSQL through cask: the files
// and the counters of their uploaders. A save inserts a new file at version 1,
// or updates the row only where it still has the version that was loaded, and
// a lost race matches writ.ErrConflict.
package persistence

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/writ"
)

// Store implements files.Store.
type Store struct{ db *cask.DB }

var _ files.Store = (*Store)(nil)

// New keeps crate's data in db, which must be migrated with migrations.FS.
func New(db *cask.DB) *Store { return &Store{db: db} }

type filePO struct {
	App         string       `db:"app_id"`
	Key         string       `db:"key"`
	Uploader    string       `db:"uploader"`
	Purpose     string       `db:"purpose"`
	Name        string       `db:"name"`
	ContentType string       `db:"content_type"`
	Size        int64        `db:"size"`
	SHA256      string       `db:"sha256"`
	Status      string       `db:"status"`
	PartSize    int64        `db:"part_size"`
	UploadID    string       `db:"upload_id"`
	Bucket      string       `db:"bucket"`
	CreatedAt   time.Time    `db:"created_at"`
	UploadUntil time.Time    `db:"upload_until"`
	CompletedAt sql.NullTime `db:"completed_at"`
	ExpiresAt   sql.NullTime `db:"expires_at"`
	DeletedAt   sql.NullTime `db:"deleted_at"`
	Version     int64        `db:"version"`
}

const fileColumns = "app_id, key, uploader, purpose, name, content_type, size, sha256, status, part_size, upload_id, bucket, created_at, upload_until, completed_at, expires_at, deleted_at, version"

func (po filePO) state() file.State {
	return file.State{
		App: po.App, Key: po.Key, Uploader: po.Uploader, Purpose: po.Purpose, Name: po.Name, ContentType: po.ContentType,
		Size: po.Size, SHA256: po.SHA256, Status: file.Status(po.Status), PartSize: po.PartSize, UploadID: po.UploadID, Bucket: po.Bucket,
		CreatedAt: po.CreatedAt.UTC(), UploadUntil: po.UploadUntil.UTC(),
		CompletedAt: timeOf(po.CompletedAt), ExpiresAt: timeOf(po.ExpiresAt), DeletedAt: timeOf(po.DeletedAt),
	}
}

func timeOf(t sql.NullTime) time.Time {
	if !t.Valid {
		return time.Time{}
	}
	return t.Time.UTC()
}

// nullable stores the zero time as NULL.
func nullable(t time.Time) sql.NullTime { return sql.NullTime{Time: t, Valid: !t.IsZero()} }

// Load returns the file of id.
func (s *Store) Load(ctx context.Context, id file.ID) (*file.File, error) {
	po, err := s.db.Get[filePO](ctx, "SELECT "+fileColumns+" FROM files WHERE app_id = @app AND key = @key", cask.Args{"app": id.App, "key": id.Key})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, file.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return file.Restore(po.state(), po.Version), nil
}

// Save writes f in one statement.
func (s *Store) Save(ctx context.Context, f *file.File) error {
	st := f.State()
	args := cask.Args{
		"app": st.App, "key": st.Key, "status": string(st.Status), "upload_id": st.UploadID, "completed": nullable(st.CompletedAt),
		"expires": nullable(st.ExpiresAt), "deleted": nullable(st.DeletedAt), "due": nullable(st.DueAt()), "next": f.Next(),
	}
	query := `UPDATE files SET status = @status, upload_id = @upload_id, completed_at = @completed, expires_at = @expires,
		deleted_at = @deleted, due_at = @due, version = @next WHERE app_id = @app AND key = @key AND version = @version`
	if f.Version() == 0 {
		// Keys are random, so one that exists is not a race but a fault.
		query = `INSERT INTO files (` + fileColumns + `, due_at) VALUES (@app, @key, @uploader, @purpose, @name, @type, @size, @sha256, @status,
			@part_size, @upload_id, @bucket, @created, @until, @completed, @expires, @deleted, @next, @due)`
		args["uploader"], args["purpose"], args["name"], args["type"] = st.Uploader, st.Purpose, st.Name, st.ContentType
		args["size"], args["sha256"], args["part_size"] = st.Size, st.SHA256, st.PartSize
		args["bucket"] = st.Bucket
		args["created"], args["until"] = st.CreatedAt, st.UploadUntil
	} else {
		args["version"] = f.Version()
	}
	res, err := s.db.Exec(ctx, query, args)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return writ.Conflict("file", st.String(), f.Version())
	}
	writ.Track(ctx, f)
	return nil
}

// Unchanged implements files.Store. It holds the row, which a change of the app's
// rules writes, and so waits for it.
func (s *Store) Unchanged(ctx context.Context, app string, revision int64) error {
	found, err := s.db.List[int64](ctx, "SELECT revision FROM apps WHERE app_id = @app FOR SHARE", cask.Args{"app": app})
	switch {
	case err != nil:
		return err
	case len(found) == 0:
		return file.ErrUnknownApp
	case found[0] != revision:
		return file.ErrSettingsChanged
	}
	return nil
}

// Astray returns how many files there are in each bucket that is not one of
// known, those that are still to be removed from the storage among them.
func (s *Store) Astray(ctx context.Context, known []string) (map[string]int64, error) {
	type bucketPO struct {
		Name  string `db:"bucket"`
		Files int64  `db:"files"`
	}
	found, err := s.db.List[bucketPO](ctx, `WITH RECURSIVE b AS (
			(SELECT bucket FROM files ORDER BY bucket LIMIT 1)
			UNION ALL SELECT (SELECT f.bucket FROM files f WHERE f.bucket > b.bucket ORDER BY f.bucket LIMIT 1) FROM b WHERE b.bucket IS NOT NULL)
		SELECT bucket, (SELECT count(*) FROM files f WHERE f.bucket = b.bucket) AS files FROM b WHERE bucket IS NOT NULL AND bucket NOT IN (@known)`,
		cask.Args{"known": known})
	out := map[string]int64{}
	for _, b := range found {
		out[b.Name] = b.Files
	}
	return out, err
}

// Admit counts an upload with one upsert, whose condition holds under the lock
// of the uploader's row: of uploads at the same time, the first that fit are
// counted and the rest change nothing.
func (s *Store) Admit(ctx context.Context, app, uploader string, size int64, limits *file.Limits, now time.Time) error {
	args := cask.Args{"app": app, "uploader": uploader, "day": day(now)}
	query := `INSERT INTO uploaders AS u (app_id, uploader, day) VALUES (@app, @uploader, @day::date)
		ON CONFLICT (app_id, uploader) DO UPDATE SET day = u.day WHERE NOT u.closed`
	if limits != nil {
		if limits.Uploads < 1 || size > limits.Bytes {
			return file.ErrLimited
		}
		// A replica whose clock is behind at midnight counts on the later day.
		query = `INSERT INTO uploaders AS u (app_id, uploader, day, day_uploads, day_bytes) VALUES (@app, @uploader, @day::date, 1, @size)
			ON CONFLICT (app_id, uploader) DO UPDATE SET day = GREATEST(u.day, EXCLUDED.day),
				day_uploads = CASE WHEN u.day >= EXCLUDED.day THEN u.day_uploads ELSE 0 END + 1,
				day_bytes = CASE WHEN u.day >= EXCLUDED.day THEN u.day_bytes ELSE 0 END + EXCLUDED.day_bytes
			WHERE NOT u.closed AND (u.day < EXCLUDED.day OR (u.day_uploads < @uploads AND u.day_bytes <= @bytes - EXCLUDED.day_bytes))`
		args["size"], args["uploads"], args["bytes"] = size, limits.Uploads, limits.Bytes
	}
	res, err := s.db.Exec(ctx, query, args)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	closed, err := s.db.Get[bool](ctx, "SELECT closed FROM uploaders WHERE app_id = @app AND uploader = @uploader", cask.Args{"app": app, "uploader": uploader})
	if err != nil {
		return err
	}
	if closed {
		return file.ErrUploaderDeleted
	}
	return file.ErrLimited
}

func day(t time.Time) string { return t.UTC().Format(time.DateOnly) }

// Hold adds to the counters of a row that Admit made.
func (s *Store) Hold(ctx context.Context, app, uploader string, n, bytes int64) error {
	res, err := s.db.Exec(ctx, "UPDATE uploaders SET files = files + @files, bytes = bytes + @bytes WHERE app_id = @app AND uploader = @uploader",
		cask.Args{"app": app, "uploader": uploader, "files": n, "bytes": bytes})
	if err != nil {
		return err
	}
	if rows, err := res.RowsAffected(); err != nil {
		return err
	} else if rows == 0 {
		return errors.New("persistence: the uploader of a file has no counters")
	}
	return nil
}

// slot is that of the counters in which a file is counted, always the same.
const slot = "ascii(right(@key::text, 1)) % 8"

// Count adds to the counters of the file's purpose and of the day of its
// upload, always in this order, so that no two transactions wait for each
// other.
func (s *Store) Count(ctx context.Context, st file.State) error {
	args := cask.Args{"app": st.App, "key": st.Key, "purpose": st.Purpose, "day": day(st.CreatedAt), "size": st.Size}
	total, daily := "", "uploads"
	switch {
	case st.Status == file.Ready:
		total = `INSERT INTO purpose_totals AS t (app_id, purpose, slot, files, bytes) VALUES (@app, @purpose, ` + slot + `, 1, @size)
			ON CONFLICT (app_id, purpose, slot) DO UPDATE SET files = t.files + 1, bytes = t.bytes + EXCLUDED.bytes`
		daily = "completed"
	case st.Status == file.Deleted && !st.CompletedAt.IsZero():
		// The day keeps it as an upload that was completed.
		total = "UPDATE purpose_totals SET files = files - 1, bytes = bytes - @size WHERE app_id = @app AND purpose = @purpose AND slot = " + slot
		daily = ""
	case st.Status == file.Deleted:
		daily = "abandoned"
	}
	if total != "" {
		if _, err := s.db.Exec(ctx, total, args); err != nil {
			return err
		}
	}
	if daily == "" {
		return nil
	}
	bytes := "0"
	if daily == "completed" {
		bytes = "@size"
	}
	_, err := s.db.Exec(ctx, `INSERT INTO upload_days AS d (app_id, day, purpose, slot, `+daily+`, completed_bytes)
		VALUES (@app, @day::date, @purpose, `+slot+`, 1, `+bytes+`)
		ON CONFLICT (app_id, day, purpose, slot) DO UPDATE SET `+daily+` = d.`+daily+` + 1, completed_bytes = d.completed_bytes + EXCLUDED.completed_bytes`, args)
	return err
}

// Close closes uploader. It waits for the lock of the row, and so for the
// uploads that are being admitted.
func (s *Store) Close(ctx context.Context, app, uploader string, now time.Time) error {
	_, err := s.db.Exec(ctx, `INSERT INTO uploaders (app_id, uploader, day, closed) VALUES (@app, @uploader, @day::date, true)
		ON CONFLICT (app_id, uploader) DO UPDATE SET closed = true`, cask.Args{"app": app, "uploader": uploader, "day": day(now)})
	return err
}

// Uploaders returns the IDs of the users and machines of app that uploaded,
// without those whom Close closed and who have no file left of purposes.
func (s *Store) Uploaders(ctx context.Context, app string, purposes []string) ([]string, error) {
	return s.db.List[string](ctx, `SELECT uploader FROM uploaders WHERE app_id = @app AND NOT closed AND uploader <> @backend
		UNION SELECT uploader FROM files WHERE app_id = @app AND uploader <> @backend AND purpose IN (@purposes) AND status <> 'deleted'
		ORDER BY uploader`, cask.Args{"app": app, "backend": file.Backend, "purposes": append([]string{""}, purposes...)})
}

// Kept returns how many files of purposes an uploader has, and whether
// Uploaders would name them.
func (s *Store) Kept(ctx context.Context, app, uploader string, purposes []string) (files int, known bool, err error) {
	type kept struct {
		Files int  `db:"files"`
		Open  bool `db:"open"`
	}
	k, err := s.db.Get[kept](ctx, `SELECT
		(SELECT count(*) FROM files WHERE app_id = @app AND uploader = @uploader AND purpose IN (@purposes) AND status <> 'deleted') AS files,
		EXISTS (SELECT 1 FROM uploaders WHERE app_id = @app AND uploader = @uploader AND NOT closed) AS open`,
		cask.Args{"app": app, "uploader": uploader, "purposes": append([]string{""}, purposes...)})
	return k.Files, k.Open || k.Files > 0, err
}

// Usage adds up the counters.
func (s *Store) Usage(ctx context.Context, app, uploader string) (file.Usage, error) {
	type usagePO struct {
		Files int64 `db:"files"`
		Bytes int64 `db:"bytes"`
	}
	where, args := "app_id = @app", cask.Args{"app": app}
	if uploader != "" {
		where += " AND uploader = @uploader"
		args["uploader"] = uploader
	}
	po, err := s.db.Get[usagePO](ctx, `SELECT COALESCE(sum(files), 0)::bigint AS files, COALESCE(sum(bytes), 0)::bigint AS bytes
		FROM uploaders WHERE `+where, args)
	return file.Usage{Files: po.Files, Bytes: po.Bytes}, err
}

// Purposes returns the purposes of the uploader's files that are not deleted.
func (s *Store) Purposes(ctx context.Context, app, uploader string) ([]string, error) {
	return s.db.List[string](ctx, "SELECT DISTINCT purpose FROM files WHERE app_id = @app AND uploader = @uploader AND status <> 'deleted' ORDER BY purpose",
		cask.Args{"app": app, "uploader": uploader})
}

// Open returns keys of the uploader's files that are not deleted.
func (s *Store) Open(ctx context.Context, app, uploader, purpose string, limit int) ([]string, error) {
	return s.db.List[string](ctx, `SELECT key FROM files WHERE app_id = @app AND uploader = @uploader AND purpose = @purpose AND status <> 'deleted' LIMIT @limit`,
		cask.Args{"app": app, "uploader": uploader, "purpose": purpose, "limit": limit})
}

// Ready returns the completed files among keys.
func (s *Store) Ready(ctx context.Context, app string, keys []string, now time.Time) ([]file.State, error) {
	return s.states(ctx, "app_id = @app AND key IN (@keys) AND status = 'ready' AND (expires_at IS NULL OR expires_at > @now)",
		cask.Args{"app": app, "keys": keys, "now": now})
}

// List returns a page of completed files. Each filter that is not asked for is
// left out of the statement, so that the page is read from an index.
func (s *Store) List(ctx context.Context, q files.ListFiles, limit int, now time.Time) ([]file.State, error) {
	where := "app_id = @app AND status = 'ready' AND (expires_at IS NULL OR expires_at > @now)"
	args := cask.Args{"app": q.App, "now": now, "limit": limit}
	if q.Uploader != "" {
		where += " AND uploader = @uploader"
		args["uploader"] = q.Uploader
	}
	if q.Purpose != "" {
		where += " AND purpose = @purpose"
		args["purpose"] = q.Purpose
	}
	if q.After.Key != "" {
		where += " AND (completed_at, key) < (@after::timestamptz, @after_key)"
		args["after"], args["after_key"] = q.After.CompletedAt, q.After.Key
	}
	return s.states(ctx, where+" ORDER BY completed_at DESC, key DESC LIMIT @limit", args)
}

func (s *Store) states(ctx context.Context, where string, args cask.Args) ([]file.State, error) {
	pos, err := s.db.List[filePO](ctx, "SELECT "+fileColumns+" FROM files WHERE "+where, args)
	if err != nil {
		return nil, err
	}
	out := make([]file.State, len(pos))
	for i, po := range pos {
		out[i] = po.state()
	}
	return out, nil
}

// Due claims the files that are due, skipping those that another replica is
// claiming.
func (s *Store) Due(ctx context.Context, now time.Time, limit int, hold time.Duration) ([]file.ID, error) {
	type idPO struct {
		App string `db:"app_id"`
		Key string `db:"key"`
	}
	pos, err := s.db.List[idPO](ctx, `UPDATE files SET due_at = @until
		WHERE (app_id, key) IN (SELECT app_id, key FROM files WHERE due_at <= @now ORDER BY due_at LIMIT @limit FOR UPDATE SKIP LOCKED)
		RETURNING app_id, key`, cask.Args{"now": now, "until": now.Add(hold), "limit": limit})
	if err != nil {
		return nil, err
	}
	out := make([]file.ID, len(pos))
	for i, po := range pos {
		out[i] = file.ID{App: po.App, Key: po.Key}
	}
	return out, nil
}

// Later moves the clean-up of a deleted file.
func (s *Store) Later(ctx context.Context, id file.ID, at time.Time) error {
	_, err := s.db.Exec(ctx, "UPDATE files SET due_at = @at WHERE app_id = @app AND key = @key AND status = 'deleted'", cask.Args{"app": id.App, "key": id.Key, "at": at})
	return err
}

// Forget drops a deleted file.
func (s *Store) Forget(ctx context.Context, id file.ID) error {
	_, err := s.db.Exec(ctx, "DELETE FROM files WHERE app_id = @app AND key = @key AND status = 'deleted'", cask.Args{"app": id.App, "key": id.Key})
	return err
}
