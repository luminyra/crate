package console

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/crate/internal/application/audit"
	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/wake"
)

// GetOverview counts files and uploads of App, or of every app when it is
// empty.
type GetOverview struct{ App string }

func (s *Service) overview(ctx context.Context, q GetOverview) (Overview, error) {
	ids := s.Apps.IDs()
	if q.App != "" {
		ids = []string{q.App}
	}
	if len(ids) == 0 {
		ids = []string{""} // of no app.
	}
	held, err := s.Store.Totals(ctx, ids)
	if err != nil {
		return Overview{}, err
	}
	out := Overview{Days: make([]Day, Days)}
	for _, id := range ids {
		if id == "" {
			continue
		}
		app, err := s.App(id)
		if errors.Is(err, file.ErrUnknownApp) && q.App == "" {
			continue // deleted since.
		}
		if err != nil {
			return Overview{}, err
		}
		out.Apps = append(out.Apps, holds(id, app, held))
	}
	first := s.now().Truncate(24*time.Hour).AddDate(0, 0, 1-Days)
	days, err := s.Store.UploadDays(ctx, ids, first)
	if err != nil {
		return Overview{}, err
	}
	for i := range out.Days {
		out.Days[i].Time = first.AddDate(0, 0, i)
	}
	for _, d := range days {
		// A replica whose clock is ahead may count on a day that is not here
		// yet.
		if i := int(d.Time.Sub(first) / (24 * time.Hour)); i >= 0 && i < Days {
			out.Days[i].Uploads = d.Uploads
			out.Total.All += d.All
			out.Total.Completed += d.Completed
			out.Total.Abandoned += d.Abandoned
			out.Total.Bytes += d.Bytes
		}
	}
	return out, nil
}

// holds adds up what the files of the app id hold, by its purposes and then by
// any other that has files.
func holds(id string, a files.App, held []Held) AppHeld {
	out := AppHeld{App: id}
	index := map[string]int{}
	for i, name := range slices.Sorted(maps.Keys(a.Purposes)) {
		index[name] = i
		out.Purposes = append(out.Purposes, Held{App: id, Purpose: name, Configured: true})
	}
	for _, h := range held {
		if h.App != id {
			continue
		}
		out.Files += h.Files
		out.Bytes += h.Bytes
		if i, ok := index[h.Purpose]; ok {
			out.Purposes[i].Usage = h.Usage
		} else if h.Files > 0 {
			out.Purposes = append(out.Purposes, h)
		}
	}
	return out
}

// Overview returns what files hold and the uploads of the last Days, of app
// unless it is empty.
func (s *Service) Overview(ctx context.Context, app string) (Overview, error) {
	return s.useCases().overview.Handle(ctx, GetOverview{App: app})
}

var family = regexp.MustCompile(`^[a-z0-9][a-z0-9!#$&^_.+-]{0,62}$`)

// Validate checks the size of the page and the filters.
func (q Search) Validate() error {
	switch {
	case q.Size < 0 || q.Size > MaxPageSize:
		return file.Invalid("page_size", "A page has at most 200 files.")
	case q.Uploader != "" && !file.ValidUploader(q.Uploader):
		return file.Invalid("uploader", "The uploader must be an ID of up to 128 letters, digits and ._-.")
	case q.Purpose != "" && !file.Plain(q.Purpose):
		return file.Invalid("purpose", "The purpose must be a name of letters, digits and ._-.")
	case q.Family != "" && !family.MatchString(q.Family):
		return file.Invalid("type_family", "The family must be the part of a content type before the slash, such as image.")
	case !q.Since.IsZero() && !q.Until.IsZero() && !q.Since.Before(q.Until):
		return file.Invalid("until", "The end must be after the start.")
	case q.Order == Largest && q.Uploader != "":
		// The largest files of an app have no index by uploader: those of one
		// among many would take many empty pages.
		return file.Invalid("order", "The files of one uploader are listed by when they were created.")
	}
	return nil
}

func (s *Service) search(ctx context.Context, q Search) (Page, error) {
	if _, err := s.App(q.App); err != nil {
		return Page{}, err
	}
	size, look := q.Size, s.Scan
	if size == 0 {
		size = DefaultPageSize
	}
	if look == 0 {
		look = scan
	}
	// Filters that no index has together may match few files or none. So the
	// page ends at the edge of what it may look at, and the next begins there.
	edge, err := s.Store.Edge(ctx, q, look)
	if err != nil {
		return Page{}, err
	}
	found, err := s.Store.Search(ctx, q, edge, size+1)
	if err != nil || len(found) <= size {
		return Page{Files: found, Next: edge}, err
	}
	last := found[size-1]
	return Page{Files: found[:size], Next: Position{CreatedAt: last.CreatedAt, Size: last.Size, Key: last.Key}}, nil
}

// Search lists files in every state.
func (s *Service) Search(ctx context.Context, q Search) (Page, error) {
	return s.useCases().search.Handle(ctx, q)
}

// GetFile reads a file in any state.
type GetFile struct{ file.ID }

// Validate checks the key.
func (q GetFile) Validate() error {
	if !file.ValidKey(q.Key) {
		return file.Invalid("key", "The key is not one of a file.")
	}
	return nil
}

func (s *Service) file(ctx context.Context, q GetFile) (Detail, error) {
	app, err := s.App(q.App)
	if err != nil {
		return Detail{}, err
	}
	f, err := s.Store.Load(ctx, q.ID)
	if err != nil {
		return Detail{}, err
	}
	out := Detail{File: f.State()}
	out.Purpose, out.Configured = app.Purposes[out.File.Purpose]
	u, err := s.Store.Uploader(ctx, q.App, out.File.Uploader, s.now())
	out.UploaderDeleted = u.Deleted
	return out, err
}

// File returns a file with what is known around it.
func (s *Service) File(ctx context.Context, id file.ID) (Detail, error) {
	return s.useCases().file.Handle(ctx, GetFile{ID: id})
}

// GetUploader reads what an uploader holds.
type GetUploader struct{ App, ID string }

// Validate checks the ID.
func (q GetUploader) Validate() error {
	if !file.ValidUploader(q.ID) {
		return file.Invalid("user_id", "The user must be an ID of up to 128 letters, digits and ._-.")
	}
	return nil
}

func (s *Service) uploader(ctx context.Context, q GetUploader) (Uploader, error) {
	app, err := s.App(q.App)
	if err != nil {
		return Uploader{}, err
	}
	u, err := s.Store.Uploader(ctx, q.App, q.ID, s.now())
	if q.ID != file.Backend {
		u.Limits = &app.Limits
	}
	return u, err
}

// Uploader returns what an uploader holds and uploaded today: nothing for one
// whom crate has never seen.
func (s *Service) Uploader(ctx context.Context, app, id string) (Uploader, error) {
	return s.useCases().uploader.Handle(ctx, GetUploader{App: app, ID: id})
}

// ListAuditEvents selects audit events.
type ListAuditEvents struct{ wake.Query }

// Validate checks the page and the filters.
func (q ListAuditEvents) Validate() error {
	if q.Limit < 0 || q.Limit > MaxAuditPageSize {
		return file.Invalid("page_size", "A page has at most 100 events.")
	}
	for name, v := range map[string]string{"app_id": q.Stream, "actor_id": q.ActorID, "action": q.Action, "resource_id": q.ResourceID} {
		if strings.ContainsRune(v, 0) || len(v) > wake.MaxName && name != "actor_id" && name != "resource_id" || len(v) > wake.MaxID {
			return file.Invalid(name, "The value is too long, or holds NUL characters.")
		}
	}
	if !q.Since.IsZero() && !q.Until.IsZero() && !q.Since.Before(q.Until) {
		return file.Invalid("until", "The end must be after the start.")
	}
	return nil
}

func (s *Service) auditEvents(ctx context.Context, q ListAuditEvents) (wake.Page, error) {
	if q.ResourceID != "" {
		// The index of resources begins with their type.
		q.ResourceType = audit.File
	}
	if _, err := q.Position(); err != nil {
		return wake.Page{}, file.Invalid("page_token", "The page token is invalid.")
	}
	return s.Audit.Query(ctx, q.Query)
}

// AuditEvents lists what operators did, the newest first.
func (s *Service) AuditEvents(ctx context.Context, q wake.Query) (wake.Page, error) {
	return s.useCases().events.Handle(ctx, ListAuditEvents{q})
}
