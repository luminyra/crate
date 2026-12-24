package files

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/writ"
)

const (
	// hold is how long a claimed file is left alone, which is also how soon
	// one whose clean-up failed is tried again.
	hold = 5 * time.Minute
	// giveUp is how many failures in a row end a run: the storage is away, and
	// the next run tries again.
	giveUp = 5
)

// CleanUp deletes the uploads that were not completed in time and the files
// whose retention ended, and removes deleted files from the storage, batch by
// batch until nothing is due, ctx ends or giveUp files in a row fail. It
// returns the failures.
//
// A file is first deleted in the database, guarded by its version, and removed
// from the storage only after that commits, so a CompleteUpload at the same
// moment either wins, and keeps the file, or finds it deleted. While addresses
// of its upload may still work, the uploader could store it again, so the row
// is kept until then and the file removed once more.
func (s *Service) CleanUp(ctx context.Context, batch int) error {
	var failed []error
	row := 0
	for {
		ids, err := s.Store.Due(ctx, s.now(), batch, hold)
		if err != nil {
			return errors.Join(append(failed, err)...)
		}
		for _, id := range ids {
			if err := s.clean(ctx, id); err != nil {
				failed = append(failed, err)
				if row++; row == giveUp || ctx.Err() != nil {
					return errors.Join(failed...)
				}
				continue
			}
			row = 0
		}
		if len(ids) > 0 {
			s.Logger.InfoContext(ctx, "cleaned up", slog.Int("files", len(ids)))
		}
		if len(ids) < batch {
			return errors.Join(failed...)
		}
	}
}

// clean cleans up one file.
func (s *Service) clean(ctx context.Context, id file.ID) error {
	out, err := s.useCases().expire.Handle(ctx, expireFile{id})
	switch {
	case errors.Is(err, writ.ErrConflict), errors.Is(err, file.ErrNotFound):
		// It was completed or deleted just now, which also says when it is due
		// next; or another replica forgot it.
		return nil
	case err != nil:
		return err
	}
	if out.held {
		s.Meter.Deleted(ctx, out.file, file.Expired)
	}
	st := out.file
	if st.Status != file.Deleted {
		return nil
	}
	// Taken before the file is removed: what is stored after that is only
	// removed by a later run.
	started := s.now()
	if err := s.clear(ctx, st); err != nil {
		// A file that expired just now is due at once again: hold it.
		return errors.Join(err, s.Store.Later(ctx, id, started.Add(hold)))
	}
	if settled := st.SettledAt(); started.Before(settled) {
		return s.Store.Later(ctx, id, settled)
	}
	return s.Store.Forget(ctx, id)
}

// clear removes what the storage has of a file. An upload that was never
// completed is aborted first, after which it cannot be assembled any more.
func (s *Service) clear(ctx context.Context, st file.State) error {
	if st.UploadID != "" && st.CompletedAt.IsZero() {
		if err := s.Storage.Abort(ctx, st); err != nil {
			return err
		}
	}
	return s.Storage.Remove(ctx, st.ID)
}
