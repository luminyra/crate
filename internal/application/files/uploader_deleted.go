package files

import (
	"context"
	"errors"
	"log/slog"

	"github.com/luminyra/crate/internal/domain/file"
)

// UploaderDeleted lets a user or machine that ward deleted, whose access token
// may live a little longer, upload no more, and deletes their files, but for
// those of purposes that keep them.
type UploaderDeleted struct{ App, Uploader string }

type uploaderDeleted struct{ s *Service }

// openBatch is how many keys are read at a time.
const openBatch = 200

// Handle deletes the files, each in a transaction of its own. A failure leaves
// the event to be delivered again, which goes on with what is left.
func (h uploaderDeleted) Handle(ctx context.Context, c UploaderDeleted) (struct{}, error) {
	s := h.s
	if !file.ValidUploader(c.Uploader) || c.Uploader == file.Backend {
		return struct{}{}, nil
	}
	app, err := s.Apps.App(c.App)
	if errors.Is(err, file.ErrUnknownApp) {
		return struct{}{}, nil
	}
	if err != nil {
		// Which files stay is not known now. The event comes again.
		return struct{}{}, err
	}
	if err := s.Store.Close(ctx, c.App, c.Uploader, s.now()); err != nil {
		return struct{}{}, err
	}
	purposes, err := s.Store.Purposes(ctx, c.App, c.Uploader)
	if err != nil {
		return struct{}{}, err
	}
	for _, name := range purposes {
		p, ok := app.Purposes[name]
		if !ok {
			// Whether it kept them is not known any more, and deleting them
			// cannot be undone.
			s.Logger.WarnContext(ctx, "files of a deleted uploader are kept: their purpose is not configured",
				slog.String("app", c.App), slog.String("uploader", c.Uploader), slog.String("purpose", name))
			continue
		}
		if p.KeepDeleted {
			continue
		}
		if err := h.purge(ctx, c, name); err != nil {
			return struct{}{}, err
		}
	}
	return struct{}{}, nil
}

func (h uploaderDeleted) purge(ctx context.Context, c UploaderDeleted, purpose string) error {
	for {
		keys, err := h.s.Store.Open(ctx, c.App, c.Uploader, purpose, openBatch)
		if err != nil {
			return err
		}
		for _, key := range keys {
			if err := h.s.erase(ctx, file.ID{App: c.App, Key: key}, file.UploaderDeleted); err != nil {
				return err
			}
		}
		if len(keys) < openBatch {
			return nil
		}
	}
}

// UploaderDeleted cleans up after a user or machine of app that ward deleted.
// Running it again finishes what a failure left undone.
func (s *Service) UploaderDeleted(ctx context.Context, app, uploader string) error {
	_, err := s.useCases().uploader.Handle(ctx, UploaderDeleted{App: app, Uploader: uploader})
	return err
}
