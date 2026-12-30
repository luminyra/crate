package crate

import (
	"context"
	"fmt"

	"github.com/luminyra/crate/event"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/envelope"
)

// Events are the functions told of what crate sends, by webhook or over NATS:
// Webhook takes them for the one, Dove and NewConsumer for the other.
//
// A function that returns an error makes crate, or the broker, send the event
// again later. The same event may arrive twice, always with the same ID: drop
// one already handled. A nil function drops its events, and so are types
// crate adds later.
type Events struct {
	// AppID is the app that the receiver serves. An event of any other fails
	// with event.ErrMalformed, so that it is logged and dropped. Empty takes
	// the events of every app.
	AppID string
	// FileCompleted is told of a file that was uploaded.
	FileCompleted func(ctx context.Context, m event.Message[event.FileCompletedData]) error
	// FileDeleted is told of a completed file that is gone, and why.
	FileDeleted func(ctx context.Context, m event.Message[event.FileDeletedData]) error
}

// Handle gives the event of body, whose ID is id, to the function of its type.
// A body that is not an event is an error matching event.ErrMalformed.
func (e Events) Handle(ctx context.Context, id string, body []byte) error {
	t, err := event.TypeOf(body)
	if err != nil {
		return fmt.Errorf("crate: %w", err)
	}
	if err := envelope.ForApp(body, e.AppID); err != nil {
		return fmt.Errorf("crate: %w", err)
	}
	switch t {
	case event.FileCompleted:
		return envelope.Deliver(ctx, id, body, e.FileCompleted)
	case event.FileDeleted:
		return envelope.Deliver(ctx, id, body, e.FileDeleted)
	}
	return nil
}

// Dove returns a dove handler of the events crate publishes to NATS, whose
// message ID is the event's ID. A body that is not an event can never be
// handled, so its error is marked dove.Permanent.
func (e Events) Dove() dove.Handler { return dove.EventHandler(e.Handle, event.ErrMalformed) }

// NewConsumer returns a consumer that gives the events of src to e, such as a
// subscription of dove/nats to Subjects("", app). Start it, or run it with srv.
func NewConsumer(src dove.Source, e Events, cfg dove.ConsumerConfig) *dove.Consumer {
	return dove.NewConsumer(src, e.Dove(), cfg)
}

// Subjects returns the NATS subject filter of every event that crate publishes
// of app under prefix, its events.subject_prefix: such as crate.events.<app>.>.
// An empty prefix means event.DefaultSubjectPrefix, and an empty app takes
// every app's.
func Subjects(prefix, app string) string { return event.Subjects(prefix, app) }
