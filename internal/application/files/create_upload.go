package files

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/errs"
)

// CreateUpload allows an upload of one file of exactly this type and size.
type CreateUpload struct {
	Caller
	// Uploader is whom a backend uploads for, or empty for the app itself. A
	// user or machine uploads for themselves.
	Uploader    string
	Purpose     string
	Name        string
	ContentType string
	Size        int64
	SHA256      string
}

// Upload is an allowed upload, and the addresses of its first parts.
type Upload struct {
	File  file.State
	Parts []PartAddress
}

type createUpload struct{ s *Service }

// Handle records the upload, starts it at the storage when it is a multipart
// one, and signs the addresses. The storage is asked only after the limits
// admitted the upload. When that fails, the pending file is cleaned up like
// any other that is never completed.
func (h createUpload) Handle(ctx context.Context, c CreateUpload) (Upload, error) {
	s := h.s
	st, err := s.useCases().admit.Handle(ctx, admitUpload(c))
	for try := 1; errors.Is(err, file.ErrSettingsChanged) && try < attempts; try++ {
		// This replica has not heard of the change yet.
		if err := s.Apps.Refresh(ctx); err != nil {
			return Upload{}, err
		}
		st, err = s.useCases().admit.Handle(ctx, admitUpload(c))
	}
	if err != nil {
		return Upload{}, err
	}
	if st.Multipart() {
		if st, err = h.start(ctx, st); err != nil {
			return Upload{}, err
		}
	}
	out := Upload{File: st}
	count, _ := st.Parts()
	for n := 1; n <= min(count, MaxBatch); n++ {
		p, _ := st.Part(n)
		a, err := s.address(st, p)
		if err != nil {
			return Upload{}, err
		}
		out.Parts = append(out.Parts, a)
	}
	return out, nil
}

func (h createUpload) start(ctx context.Context, st file.State) (file.State, error) {
	id, err := h.s.Storage.Start(ctx, st)
	if err != nil {
		return st, err
	}
	started, err := h.s.useCases().start.Handle(ctx, startUpload{ID: st.ID, UploadID: id})
	if err != nil {
		// No one else knows the storage's upload: discard it, also when the
		// caller is gone.
		st.UploadID = id
		if aerr := h.s.Storage.Abort(context.WithoutCancel(ctx), st); aerr != nil {
			h.s.Logger.WarnContext(ctx, "a multipart upload is left at the storage", slog.String("app", st.App), slog.Any("error", aerr))
		}
	}
	return started, err
}

// CreateUpload allows an upload and returns where to send its parts.
func (s *Service) CreateUpload(ctx context.Context, c CreateUpload) (Upload, error) {
	up, err := s.useCases().create.Handle(ctx, c)
	if err != nil {
		if code, ok := errs.Code.Outer(err); ok {
			s.Meter.Refused(ctx, c.App, code)
		}
		return up, err
	}
	s.Meter.Created(ctx, c.App, c.Purpose)
	return up, nil
}

// admitUpload records an upload that the purpose takes from the caller and
// that their limits allow. The rules that this replica has must be those that
// the database has now: a file of a purpose, or an app, that is gone would never
// be deleted.
type admitUpload CreateUpload

type admitUploadHandler struct{ s *Service }

func (h admitUploadHandler) Handle(ctx context.Context, c admitUpload) (file.State, error) {
	s := h.s
	app, err := s.Apps.App(c.App)
	if err != nil {
		return file.State{}, err
	}
	if err := s.Store.Unchanged(ctx, c.App, app.Revision); err != nil {
		return file.State{}, err
	}
	p, ok := app.Purposes[c.Purpose]
	if !ok {
		return file.State{}, file.ErrUnknownPurpose
	}
	uploader, limits := c.ID, &app.Limits
	switch {
	case c.Backend:
		uploader, limits = c.Uploader, nil
		if uploader == "" {
			uploader = file.Backend
		}
	case c.Machine && !p.Uploaders.Machines, !c.Machine && !p.Uploaders.Users:
		return file.State{}, file.ErrPurposeForbidden
	}
	if !p.Closed && !s.Storage.Has(p.Bucket) {
		return file.State{}, fmt.Errorf("%w: the bucket %q of the purpose %s is not in the configuration", file.ErrUnavailable, p.Bucket, p.Name)
	}
	now := s.now()
	f, err := file.NewUpload(file.Spec{
		App: c.App, Uploader: uploader, Name: c.Name, ContentType: c.ContentType, Size: c.Size, SHA256: c.SHA256,
	}, p, s.Rules, now)
	if err != nil {
		return file.State{}, err
	}
	if err := s.Store.Admit(ctx, c.App, uploader, c.Size, limits, now); err != nil {
		return file.State{}, err
	}
	if err := s.Store.Save(ctx, f); err != nil {
		return file.State{}, err
	}
	return f.State(), s.Store.Count(ctx, f.State())
}

// startUpload records the storage's name of a multipart upload.
type startUpload struct {
	file.ID
	UploadID string
}

type startUploadHandler struct{ s *Service }

func (h startUploadHandler) Handle(ctx context.Context, c startUpload) (file.State, error) {
	f, err := h.s.Store.Load(ctx, c.ID)
	if err != nil {
		return file.State{}, err
	}
	if err := f.Start(c.UploadID); err != nil {
		if errors.Is(err, file.ErrNotFound) {
			// Its uploader was deleted meanwhile.
			err = file.ErrUploaderDeleted
		}
		return file.State{}, err
	}
	return f.State(), h.s.Store.Save(ctx, f)
}
