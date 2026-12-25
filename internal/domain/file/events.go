package file

import (
	"uuid"

	"github.com/luminyra/writ"
)

// The names of crate's domain events.
const (
	EventCompleted = "file.completed"
	EventRemoved   = "file.deleted"
)

// Reason says why a file was deleted.
type Reason string

// The reasons of a deletion.
const (
	ByUploader      Reason = "uploader"
	ByBackend       Reason = "backend"
	ByOperator      Reason = "operator"
	Expired         Reason = "expired"
	UploaderDeleted Reason = "uploader_deleted"
)

// Completed tells that a file was uploaded. ID identifies the event for those
// who receive it.
type Completed struct {
	writ.EventMeta
	ID   string
	File State
}

// Removed tells that a completed file was deleted, and why. ID identifies the
// event for those who receive it.
type Removed struct {
	writ.EventMeta
	ID     string
	File   State
	Reason Reason
}

func newEventID() string { return uuid.NewV7().String() }
