package files

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/luminyra/crate/internal/domain/file"
)

// The bounds of a page of files.
const (
	DefaultPageSize = 50
	MaxPageSize     = 200
	// MaxVariants is the most variants of one GetDownloads.
	MaxVariants = file.MaxVariants
)

// visible returns st unless it is gone for callers: deleted, or due to be by
// the next clean-up.
func (s *Service) visible(st file.State) (file.State, error) {
	if due := st.DueAt(); st.Status == file.Deleted || !due.IsZero() && !s.now().Before(due) {
		return file.State{}, file.ErrNotFound
	}
	return st, nil
}

// GetPartAddresses asks for new addresses of parts of a pending upload.
type GetPartAddresses struct {
	Caller
	Key     string
	Numbers []int
}

// Validate checks how many parts are asked for.
func (q GetPartAddresses) Validate() error {
	if len(q.Numbers) == 0 || len(q.Numbers) > MaxBatch {
		return file.Invalid("numbers", "Name 1 to 100 parts.")
	}
	return nil
}

func (s *Service) partAddresses(ctx context.Context, q GetPartAddresses) ([]PartAddress, error) {
	if err := q.may(q.Key); err != nil {
		return nil, err
	}
	st, err := s.uploadable(ctx, file.ID{App: q.App, Key: q.Key})
	if err != nil {
		return nil, err
	}
	if st.Multipart() && st.UploadID == "" {
		// The storage did not answer when the upload was created, whose caller
		// was told so.
		return nil, file.ErrNotFound
	}
	out := make([]PartAddress, len(q.Numbers))
	for i, n := range q.Numbers {
		p, ok := st.Part(n)
		if !ok {
			return nil, file.Invalid("numbers", "The file has no such part.")
		}
		if out[i], err = s.address(st, p); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// PartAddresses returns new addresses of parts of a pending upload.
func (s *Service) PartAddresses(ctx context.Context, c Caller, key string, numbers []int) ([]PartAddress, error) {
	return s.useCases().parts.Handle(ctx, GetPartAddresses{Caller: c, Key: key, Numbers: numbers})
}

// GetFile asks for a file of the caller's app.
type GetFile struct {
	Caller
	Key string
}

func (s *Service) getFile(ctx context.Context, q GetFile) (file.State, error) {
	if err := q.may(q.Key); err != nil {
		return file.State{}, err
	}
	f, err := s.Store.Load(ctx, file.ID{App: q.App, Key: q.Key})
	if err != nil {
		return file.State{}, err
	}
	return s.visible(f.State())
}

// File returns a file, pending or completed.
func (s *Service) File(ctx context.Context, c Caller, key string) (file.State, error) {
	return s.useCases().get.Handle(ctx, GetFile{Caller: c, Key: key})
}

// Cursor is the last file of a page.
type Cursor struct {
	CompletedAt time.Time
	Key         string
}

// ListFiles asks for a page of an app's completed files.
type ListFiles struct {
	App string
	// Uploader and Purpose, when not empty, are whose and which files.
	Uploader, Purpose string
	Size              int
	After             Cursor
}

// Validate checks the page and the uploader.
func (q ListFiles) Validate() error {
	if q.Size < 0 || q.Size > MaxPageSize {
		return file.Invalid("page_size", "A page has at most 200 files.")
	}
	return validOwner(q.Uploader)
}

func validOwner(uploader string) error {
	if uploader != "" && !file.ValidUploader(uploader) {
		return file.Invalid("uploader", "The uploader must be an ID of up to 128 letters, digits and ._-.")
	}
	return nil
}

// Page is a page of files. Next is zero on the last one.
type Page struct {
	Files []file.State
	Next  Cursor
}

func (s *Service) listFiles(ctx context.Context, q ListFiles) (Page, error) {
	size := q.Size
	if size == 0 {
		size = DefaultPageSize
	}
	found, err := s.Store.List(ctx, q, size+1, s.now())
	if err != nil || len(found) <= size {
		return Page{Files: found}, err
	}
	last := found[size-1]
	return Page{Files: found[:size], Next: Cursor{last.CompletedAt, last.Key}}, nil
}

// ListFiles returns a page of completed files, the last completed first.
func (s *Service) ListFiles(ctx context.Context, q ListFiles) (Page, error) {
	return s.useCases().list.Handle(ctx, q)
}

// GetDownloads asks where files are.
type GetDownloads struct {
	Caller
	Keys []string
	// Variants are the names of variants of images to return as well.
	Variants []string
}

// Validate checks how much is asked for.
func (q GetDownloads) Validate() error {
	if len(q.Keys) > MaxBatch {
		return file.Invalid("keys", "Name at most 100 files.")
	}
	if len(q.Variants) > MaxVariants {
		return file.Invalid("variants", "Name at most 10 variants.")
	}
	return nil
}

// Download is where a completed file is.
type Download struct {
	File file.State
	// Unavailable says that the storage cannot give the file now, and there is
	// no address of it. The other files go on.
	Unavailable bool
	URL         string
	ExpiresAt   time.Time
	// Variants are the addresses of its variants, by name.
	Variants map[string]string
}

// getDownloads returns the addresses in the order of the keys, each once,
// without the files that are not there or not for the caller.
func (s *Service) getDownloads(ctx context.Context, q GetDownloads) ([]Download, error) {
	app, err := s.Apps.App(q.App)
	if err != nil {
		return nil, err
	}
	purposes := app.Purposes
	for _, name := range q.Variants {
		if !hasVariant(purposes, name) {
			return nil, file.Invalid("variants", "No purpose of the app has a variant of that name.")
		}
	}
	keys := make([]string, 0, len(q.Keys))
	for _, k := range q.Keys {
		if file.ValidKey(k) && !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil, nil
	}
	found, err := s.Store.Ready(ctx, q.App, keys, s.now())
	if err != nil {
		return nil, err
	}
	byKey := make(map[string]file.State, len(found))
	for _, f := range found {
		byKey[f.Key] = f
	}
	out := make([]Download, 0, len(found))
	for _, k := range keys {
		f, ok := byKey[k]
		// A purpose no longer configured is open to nobody but the uploader and
		// the backend.
		p := purposes[f.Purpose]
		shared := p.Downloads == file.ToApp
		if !ok || !q.Backend && f.Uploader != q.ID && !shared {
			continue
		}
		a, err := s.Storage.DownloadAddress(f, shared)
		if errors.Is(err, file.ErrUnavailable) {
			s.Logger.ErrorContext(ctx, "a file has no address", slog.String("app", f.App), slog.Any("error", err))
			out = append(out, Download{File: f, Unavailable: true})
			continue
		}
		if err != nil {
			return nil, err
		}
		d := Download{File: f, URL: a.URL, ExpiresAt: a.ExpiresAt}
		for _, name := range q.Variants {
			if v, ok := p.Variant(name, f.ContentType); ok && s.Variants != nil {
				if d.Variants == nil {
					d.Variants = map[string]string{}
				}
				d.Variants[name] = s.Variants.Address(f, v, a.ExpiresAt)
			}
		}
		out = append(out, d)
	}
	return out, nil
}

func hasVariant(purposes map[string]file.Purpose, name string) bool {
	for _, p := range purposes {
		if slices.ContainsFunc(p.Variants, func(v file.Variant) bool { return v.Name == name }) {
			return true
		}
	}
	return false
}

// Downloads returns the addresses of the completed files among keys that the
// caller may read, with those of their variants.
func (s *Service) Downloads(ctx context.Context, c Caller, keys, variants []string) ([]Download, error) {
	return s.useCases().downloads.Handle(ctx, GetDownloads{Caller: c, Keys: keys, Variants: variants})
}

// GetUsage asks how much an uploader, or without one the app, holds.
type GetUsage struct{ App, Uploader string }

// Validate checks the uploader.
func (q GetUsage) Validate() error { return validOwner(q.Uploader) }

func (s *Service) getUsage(ctx context.Context, q GetUsage) (file.Usage, error) {
	return s.Store.Usage(ctx, q.App, q.Uploader)
}

// Usage returns how much the completed files of an uploader, or of the app,
// hold.
func (s *Service) Usage(ctx context.Context, app, uploader string) (file.Usage, error) {
	return s.useCases().usage.Handle(ctx, GetUsage{App: app, Uploader: uploader})
}
