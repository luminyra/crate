// Package audit names what crate records of operators: which app, what they
// did and to which file. Who did it comes from the wake.Origin that the API
// puts in the context. The records are github.com/luminyra/wake events in a
// stream per app; a command that records with the context of its transaction
// commits the change and its record together.
package audit

import (
	"context"

	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/wake"
)

// The actions.
const (
	OpenFile   = "file.open"
	DeleteFile = "file.delete"
)

// File is the type of the resources.
const File = "file"

// Recorder records events; *wake.Recorder is one.
type Recorder interface {
	Record(ctx context.Context, e wake.Event) (wake.Event, error)
}

// Record records that an operator did action to s, a file in state status
// before, for reason. The file's name, which someone wrote, is left out. A nil
// r records nothing.
func Record(ctx context.Context, r Recorder, action string, s file.State, status file.Status, reason string) error {
	if r == nil {
		return nil
	}
	_, err := r.Record(ctx, wake.Event{
		Stream: s.App, Action: action, Resource: wake.Resource{Type: File, ID: s.Key}, Outcome: wake.Success, Reason: reason,
		Attrs: map[string]any{"uploader": s.Uploader, "purpose": s.Purpose, "content_type": s.ContentType, "size": s.Size, "state": string(status)},
	})
	return err
}
