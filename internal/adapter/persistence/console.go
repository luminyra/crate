package persistence

import (
	"context"
	"errors"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/crate/internal/application/console"
	"github.com/luminyra/crate/internal/domain/file"
)

var _ console.Store = (*Store)(nil)

// Totals adds up the slots of the counters of each purpose.
func (s *Store) Totals(ctx context.Context, apps []string) ([]console.Held, error) {
	type totalPO struct {
		App     string `db:"app_id"`
		Purpose string `db:"purpose"`
		Files   int64  `db:"files"`
		Bytes   int64  `db:"bytes"`
	}
	pos, err := s.db.List[totalPO](ctx, `SELECT app_id, purpose, sum(files)::bigint AS files, sum(bytes)::bigint AS bytes
		FROM purpose_totals WHERE app_id IN (@apps) GROUP BY app_id, purpose ORDER BY app_id, purpose`, cask.Args{"apps": apps})
	if err != nil {
		return nil, err
	}
	out := make([]console.Held, len(pos))
	for i, po := range pos {
		out[i] = console.Held{App: po.App, Purpose: po.Purpose, Files: po.Files, Bytes: po.Bytes}
	}
	return out, nil
}

// UploadDays adds up the counters of each day.
func (s *Store) UploadDays(ctx context.Context, apps []string, since time.Time) ([]console.Day, error) {
	type dayPO struct {
		Day       time.Time `db:"day"`
		Uploads   int64     `db:"uploads"`
		Completed int64     `db:"completed"`
		Abandoned int64     `db:"abandoned"`
		Bytes     int64     `db:"completed_bytes"`
	}
	pos, err := s.db.List[dayPO](ctx, `SELECT day, sum(uploads)::bigint AS uploads, sum(completed)::bigint AS completed,
			sum(abandoned)::bigint AS abandoned, sum(completed_bytes)::bigint AS completed_bytes
		FROM upload_days WHERE app_id IN (@apps) AND day >= @since::date GROUP BY day`, cask.Args{"apps": apps, "since": day(since)})
	if err != nil {
		return nil, err
	}
	out := make([]console.Day, len(pos))
	for i, po := range pos {
		out[i] = console.Day{Time: po.Day.UTC(), All: po.Uploads, Completed: po.Completed, Abandoned: po.Abandoned, Bytes: po.Bytes}
	}
	return out, nil
}

// ForgetDays drops the counters of old days.
func (s *Store) ForgetDays(ctx context.Context, before time.Time) error {
	_, err := s.db.Exec(ctx, "DELETE FROM upload_days WHERE day < @before::date", cask.Args{"before": day(before)})
	return err
}

// Uploader reads the counters of an uploader.
func (s *Store) Uploader(ctx context.Context, app, id string, now time.Time) (console.Uploader, error) {
	type uploaderPO struct {
		Files      int64 `db:"files"`
		Bytes      int64 `db:"bytes"`
		DayUploads int64 `db:"day_uploads"`
		DayBytes   int64 `db:"day_bytes"`
		Closed     bool  `db:"closed"`
	}
	po, err := s.db.Get[uploaderPO](ctx, `SELECT files, bytes, closed, CASE WHEN day >= @day::date THEN day_uploads ELSE 0 END AS day_uploads,
			CASE WHEN day >= @day::date THEN day_bytes ELSE 0 END AS day_bytes
		FROM uploaders WHERE app_id = @app AND uploader = @uploader`, cask.Args{"app": app, "uploader": id, "day": day(now)})
	if err != nil && !errors.Is(err, cask.ErrNotFound) {
		return console.Uploader{}, err
	}
	return console.Uploader{
		App: app, ID: id, Held: file.Usage{Files: po.Files, Bytes: po.Bytes}, Today: file.Usage{Files: po.DayUploads, Bytes: po.DayBytes}, Deleted: po.Closed,
	}, nil
}

// lookup is how the files of a search are found: by the conditions that an
// index has in the search's order, and the rest, which is checked file by
// file.
type lookup struct {
	indexed, rest string
	// order are the columns that the list is ordered by, both descending.
	order string
	args  cask.Args
}

// statuses are the statuses as SQL.
var statuses = map[file.Status]string{file.Pending: "'pending'", file.Ready: "'ready'", file.Deleted: "'deleted'"}

func lookUp(q console.Search) lookup {
	l := lookup{indexed: "app_id = @app", order: "created_at, key", args: cask.Args{"app": q.App}}
	filter := func(on bool, indexed bool, clause, name string, value any) bool {
		if !on {
			return false
		}
		if name != "" {
			l.args[name] = value
		}
		if indexed {
			l.indexed += " AND " + clause
		} else {
			l.rest += " AND " + clause
		}
		return indexed
	}
	newest := q.Order == console.Newest
	if !newest {
		l.order = "size, key"
	}
	// There is an index for one of these filters at a time. The first has the
	// fewest files, as a rule.
	free := newest
	free = !filter(q.Uploader != "", free, "uploader = @uploader", "uploader", q.Uploader) && free
	// The status is in the statement, not an argument, or a plan for any
	// argument could not use the index, which leaves out the ready files.
	free = !filter(statuses[q.Status] != "", free && q.Status != file.Ready, "status = "+statuses[q.Status], "", nil) && free
	free = !filter(q.Purpose != "", free, "purpose = @purpose", "purpose", q.Purpose) && free
	filter(q.Family != "", free, "split_part(content_type, '/', 1) = @family", "family", q.Family)
	filter(!q.Since.IsZero(), newest, "created_at >= @since", "since", q.Since)
	filter(!q.Until.IsZero(), newest, "created_at < @until", "until", q.Until)
	if q.After.Key != "" {
		filter(true, true, l.compare("<", "after", q.After, newest), "after_key", q.After.Key)
	}
	return l
}

// compare returns the condition that a file is on the side op of p in the
// order, and binds the first value of p as name. The key is bound as name_key.
func (l lookup) compare(op, name string, p console.Position, newest bool) string {
	cast := "::bigint"
	l.args[name] = p.Size
	if newest {
		cast, l.args[name] = "::timestamptz", p.CreatedAt
	}
	return "(" + l.order + ") " + op + " (@" + name + cast + ", @" + name + "_key)"
}

func (l lookup) descending() string {
	if l.order == "size, key" {
		return " ORDER BY size DESC, key DESC"
	}
	return " ORDER BY created_at DESC, key DESC"
}

// Search lists files. Only the filters asked for are in the statement, so that
// it is read from an index.
func (s *Store) Search(ctx context.Context, q console.Search, through console.Position, limit int) ([]file.State, error) {
	l := lookUp(q)
	where := l.indexed + l.rest
	if through.Key != "" {
		where += " AND " + l.compare(">=", "through", through, q.Order == console.Newest)
		l.args["through_key"] = through.Key
	}
	l.args["limit"] = limit
	return s.states(ctx, where+l.descending()+" LIMIT @limit", l.args)
}

// Edge finds the n-th file in the index that Search reads. Files that are
// created meanwhile come before it, so the pages neither miss nor repeat one.
func (s *Store) Edge(ctx context.Context, q console.Search, n int) (console.Position, error) {
	type edgePO struct {
		CreatedAt time.Time `db:"created_at"`
		Size      int64     `db:"size"`
		Key       string    `db:"key"`
	}
	l := lookUp(q)
	if l.rest == "" {
		return console.Position{}, nil
	}
	// The arguments of the rest are not used.
	args := l.args
	args["skip"] = n - 1
	po, err := s.db.Get[edgePO](ctx, "SELECT created_at, size, key FROM files WHERE "+l.indexed+l.descending()+" OFFSET @skip LIMIT 1", args)
	if errors.Is(err, cask.ErrNotFound) {
		return console.Position{}, nil
	}
	return console.Position{CreatedAt: po.CreatedAt.UTC(), Size: po.Size, Key: po.Key}, err
}
