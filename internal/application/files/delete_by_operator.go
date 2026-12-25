package files

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/luminyra/crate/internal/application/audit"
	"github.com/luminyra/crate/internal/domain/file"
)

// MaxReason is the longest reason that an operator gives, in characters.
const MaxReason = 500

// DeleteByOperator deletes a file of any app as DeleteFile does, and records
// which operator did, and why. It changes and records nothing when the file is
// deleted already, and fails with file.ErrNotFound once nothing is left of it.
type DeleteByOperator struct {
	file.ID
	Reason string
}

// Validate checks the reason.
func (c DeleteByOperator) Validate() error {
	if strings.TrimSpace(c.Reason) == "" {
		return file.Invalid("reason", "Say why the file is deleted.")
	}
	return validReason(c.Reason)
}

func validReason(reason string) error {
	if utf8.RuneCountInString(reason) > MaxReason || strings.ContainsRune(reason, 0) {
		return file.Invalid("reason", "The reason must be at most 500 characters, without NUL.")
	}
	return nil
}

type deleteByOperator struct{ s *Service }

func (h deleteByOperator) Handle(ctx context.Context, c DeleteByOperator) (erased, error) {
	out, err := h.s.release(ctx, c.ID, func(f *file.File) (bool, bool) { return f.Delete(file.ByOperator, h.s.now()) })
	if err != nil || !out.changed {
		return out, err
	}
	before := file.Pending
	if out.held {
		before = file.Ready
	}
	return out, audit.Record(ctx, h.s.Audit, audit.DeleteFile, out.file, before, strings.TrimSpace(c.Reason))
}

// DeleteByOperator deletes the file of id for an operator and returns it.
func (s *Service) DeleteByOperator(ctx context.Context, id file.ID, reason string) (file.State, error) {
	out, err := retried(func() (erased, error) {
		return s.useCases().operator.Handle(ctx, DeleteByOperator{ID: id, Reason: reason})
	})
	if err == nil && out.held {
		s.Meter.Deleted(ctx, out.file, file.ByOperator)
	}
	return out.file, err
}
