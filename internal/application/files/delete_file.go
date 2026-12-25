package files

import (
	"context"
	"errors"

	"github.com/luminyra/crate/internal/domain/file"
)

// DeleteFile deletes a file, completed or not. From then on nobody gets its
// address; the clean-up removes it from the storage. It is idempotent, also
// once nothing is left of the file.
type DeleteFile struct {
	Caller
	Key string
}

type deleteFile struct{ s *Service }

func (h deleteFile) Handle(ctx context.Context, c DeleteFile) (struct{}, error) {
	if err := c.may(c.Key); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.s.erase(ctx, file.ID{App: c.App, Key: c.Key}, c.reason())
}

// DeleteFile deletes a file.
func (s *Service) DeleteFile(ctx context.Context, c Caller, key string) error {
	_, err := s.useCases().remove.Handle(ctx, DeleteFile{Caller: c, Key: key})
	return err
}

// erase deletes the file of id for reason, unless it is gone already.
func (s *Service) erase(ctx context.Context, id file.ID, reason file.Reason) error {
	out, err := retried(func() (erased, error) { return s.useCases().erase.Handle(ctx, eraseFile{id, reason}) })
	if errors.Is(err, file.ErrNotFound) {
		return nil
	}
	if err == nil && out.held {
		s.Meter.Deleted(ctx, out.file, reason)
	}
	return err
}

// eraseFile deletes a file for Reason and counts it as held no more.
type eraseFile struct {
	file.ID
	Reason file.Reason
}

// erased is the file, whether the command deleted it, and whether it was held
// until then.
type erased struct {
	file          file.State
	changed, held bool
}

type eraseFileHandler struct{ s *Service }

func (h eraseFileHandler) Handle(ctx context.Context, c eraseFile) (erased, error) {
	return h.s.release(ctx, c.ID, func(f *file.File) (bool, bool) { return f.Delete(c.Reason, h.s.now()) })
}

// expireFile deletes a file that was not completed in time, or whose
// retention has ended, and leaves any other as it is.
type expireFile struct{ file.ID }

type expireFileHandler struct{ s *Service }

func (h expireFileHandler) Handle(ctx context.Context, c expireFile) (erased, error) {
	return h.s.release(ctx, c.ID, func(f *file.File) (bool, bool) { return f.Expire(h.s.now()) })
}

// release saves what change deleted, in the transaction of the command in
// ctx, with the usage of its uploader.
func (s *Service) release(ctx context.Context, id file.ID, change func(*file.File) (held, changed bool)) (erased, error) {
	f, err := s.Store.Load(ctx, id)
	if err != nil {
		return erased{}, err
	}
	held, changed := change(f)
	st := f.State()
	if !changed {
		return erased{file: st}, nil
	}
	if err := s.Store.Save(ctx, f); err != nil {
		return erased{}, err
	}
	if held {
		if err := s.Store.Hold(ctx, st.App, st.Uploader, -1, -st.Size); err != nil {
			return erased{}, err
		}
	}
	return erased{st, changed, held}, s.Store.Count(ctx, st)
}
