package files

import (
	"context"
	"strings"
	"time"

	"github.com/luminyra/crate/internal/application/audit"
	"github.com/luminyra/crate/internal/domain/file"
)

// openFor is how long the addresses that an operator gets work.
const openFor = 5 * time.Minute

// OpenFile gives an operator addresses of a completed file of any app, and
// records who asked for them. Nobody gets one without the record: it commits
// first.
type OpenFile struct {
	file.ID
	// Attachment has a browser save the file rather than show it.
	Attachment bool
	Reason     string
}

// Validate checks the reason, which is optional.
func (c OpenFile) Validate() error { return validReason(c.Reason) }

// Opened are the addresses of a file and of its variants by name.
type Opened struct {
	URL       string
	ExpiresAt time.Time
	Variants  map[string]string
}

type openFile struct{ s *Service }

func (h openFile) Handle(ctx context.Context, c OpenFile) (Opened, error) {
	s := h.s
	f, err := s.Store.Load(ctx, c.ID)
	if err != nil {
		return Opened{}, err
	}
	st, err := s.visible(f.State())
	if err != nil {
		return Opened{}, err
	}
	if st.Status != file.Ready {
		return Opened{}, file.ErrNotUploaded
	}
	a, err := s.Storage.OperatorAddress(st, c.Attachment, openFor)
	if err != nil {
		return Opened{}, err
	}
	out := Opened{URL: a.URL, ExpiresAt: a.ExpiresAt, Variants: map[string]string{}}
	app, err := s.Apps.App(st.App)
	if err != nil {
		return Opened{}, err
	}
	p := app.Purposes[st.Purpose]
	if s.Variants != nil && file.Image(st.ContentType) {
		for _, v := range p.Variants {
			out.Variants[v.Name] = s.Variants.Address(st, v, a.ExpiresAt)
		}
	}
	return out, audit.Record(ctx, s.Audit, audit.OpenFile, st, st.Status, strings.TrimSpace(c.Reason))
}

// OpenFile returns addresses of a file for an operator.
func (s *Service) OpenFile(ctx context.Context, c OpenFile) (Opened, error) {
	out, err := s.useCases().open.Handle(ctx, c)
	if err != nil {
		return Opened{}, err
	}
	return out, nil
}
