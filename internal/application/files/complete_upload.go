package files

import (
	"context"

	"github.com/luminyra/crate/internal/domain/file"
)

// CompleteUpload says that every part of a file is in the storage. It is
// idempotent.
type CompleteUpload struct {
	Caller
	Key string
}

type completeUpload struct{ s *Service }

// Handle checks the file at the storage, outside any transaction, and then
// records that it is there. The record is guarded by the version that it
// loads after the check: a clean-up or deletion at the same moment either
// loses, and leaves the file, or committed first, and then the file is not
// found. The clean-up touches the storage only after its deletion committed.
func (h completeUpload) Handle(ctx context.Context, c CompleteUpload) (file.State, error) {
	if err := c.may(c.Key); err != nil {
		return file.State{}, err
	}
	s, id := h.s, file.ID{App: c.App, Key: c.Key}
	return retried(func() (file.State, error) {
		f, err := s.Store.Load(ctx, id)
		if err != nil {
			return file.State{}, err
		}
		st := f.State()
		if st.Status == file.Ready {
			return s.visible(st)
		}
		if st, err = s.visible(st); err != nil {
			return st, err
		}
		if err := s.arrived(ctx, st); err != nil {
			return file.State{}, err
		}
		done, err := s.useCases().record.Handle(ctx, recordCompletion{id})
		if err != nil {
			return file.State{}, err
		}
		if done.now {
			s.Meter.Completed(ctx, done.file)
		}
		return done.file, nil
	})
}

// arrived returns nil once the storage holds the file that was announced.
func (s *Service) arrived(ctx context.Context, st file.State) error {
	if st.Multipart() {
		if st.UploadID == "" {
			return file.ErrNotUploaded
		}
		if err := s.Storage.Finish(ctx, st); err != nil {
			return err
		}
	}
	o, err := s.Storage.Head(ctx, st)
	if err != nil {
		return err
	}
	if !st.Matches(o.ContentType, o.Size) {
		return file.ErrNotUploaded
	}
	return nil
}

// CompleteUpload makes an uploaded file available and returns it.
func (s *Service) CompleteUpload(ctx context.Context, c Caller, key string) (file.State, error) {
	return s.useCases().complete.Handle(ctx, CompleteUpload{Caller: c, Key: key})
}

// recordCompletion makes a pending file ready and counts it as held.
type recordCompletion struct{ file.ID }

// recorded is the file, and whether this command completed it.
type recorded struct {
	file file.State
	now  bool
}

type recordCompletionHandler struct{ s *Service }

func (h recordCompletionHandler) Handle(ctx context.Context, c recordCompletion) (recorded, error) {
	s := h.s
	f, err := s.Store.Load(ctx, c.ID)
	if err != nil {
		return recorded{}, err
	}
	app, err := s.Apps.App(c.App)
	if err != nil {
		return recorded{}, err
	}
	changed, err := f.Complete(app.Purposes[f.State().Purpose].Retention, s.now())
	if err != nil || !changed {
		return recorded{file: f.State()}, err
	}
	if err := s.Store.Save(ctx, f); err != nil {
		return recorded{}, err
	}
	st := f.State()
	if err := s.Store.Hold(ctx, st.App, st.Uploader, 1, st.Size); err != nil {
		return recorded{}, err
	}
	return recorded{st, true}, s.Store.Count(ctx, st)
}
