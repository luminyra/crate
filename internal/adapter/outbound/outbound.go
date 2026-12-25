// Package outbound tells other services what became of files. Its Commit layer
// runs each command of package files in a transaction, stages the events of
// the command in the outbox, which a relay publishes to NATS JetStream, and
// queues those that an app's webhook endpoint takes in hail, in the same
// transaction.
package outbound

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/luminyra/cask"
	"github.com/luminyra/crate/event"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/hail"
	"github.com/luminyra/writ"
	"github.com/luminyra/writ/writsql"
)

// Enqueuer queues webhooks in the transaction of the context, as *hail.Queue
// does when given no transaction.
type Enqueuer interface {
	Enqueue(ctx context.Context, tx *sql.Tx, events ...hail.Event) error
}

// Events maps crate's domain events to the events other services receive.
type Events struct {
	// Prefix comes before the app and the type in each subject.
	Prefix string
	// Queue takes the webhooks, and Accepts says whether an app's endpoint
	// takes a type of event.
	Queue   Enqueuer
	Accepts func(app string, t event.Type) bool
}

// Commit returns the transaction layer of crate's commands, for
// files.Service.Commit. box, built on the pool of db, takes the events for
// NATS; nil publishes none.
func (e *Events) Commit(db *cask.DB, box *outbox.Outbox) writ.Middleware {
	sinks := []writsql.Sink{e.queue}
	if box != nil {
		sinks = append(sinks, writsql.Outbox(db, box, e.Messages, writsql.WithoutHeaders()))
	}
	return writsql.CommitTo(db, sinks...)
}

// Messages maps a domain event to its event on NATS: on the subject of its app
// and type, keyed by the file, with crate's headers.
func (e *Events) Messages(_ context.Context, ev writ.Event) ([]dove.Message, error) {
	out, ok, err := outward(ev)
	if !ok || err != nil {
		return nil, err
	}
	return []dove.Message{{
		ID: out.id, Topic: event.Subject(e.Prefix, out.file.App, out.typ), Key: out.file.String(), Payload: out.payload, Time: ev.OccurredAt(),
		Headers: map[string]string{
			dove.HeaderContentType: "application/json", event.HeaderType: string(out.typ), event.HeaderApp: out.file.App,
			event.HeaderUploader: out.file.Uploader,
		},
	}}, nil
}

// queue queues the events that an app's endpoint takes, with the same ID and
// payload as on NATS, in the transaction of ctx.
func (e *Events) queue(ctx context.Context, raised []writ.Event) error {
	var hooks []hail.Event
	for _, ev := range raised {
		out, ok, err := outward(ev)
		if err != nil {
			return err
		}
		if ok && e.Accepts(out.file.App, out.typ) {
			hooks = append(hooks, hail.Event{ID: out.id, Tenant: out.file.App, Key: out.file.Key, Type: string(out.typ), Payload: out.payload})
		}
	}
	if len(hooks) == 0 {
		return nil
	}
	return e.Queue.Enqueue(ctx, nil, hooks...)
}

// outwardEvent is a domain event as others receive it.
type outwardEvent struct {
	id      string
	file    file.State
	typ     event.Type
	payload []byte
}

// outward returns the event others receive of ev, and false for one that stays
// inside crate.
func outward(ev writ.Event) (outwardEvent, bool, error) {
	var out outwardEvent
	var data any
	switch ev := ev.(type) {
	case *file.Completed:
		out = outwardEvent{id: ev.ID, file: ev.File, typ: event.FileCompleted}
		data = event.FileCompletedData{File: fileOf(ev.File)}
	case *file.Removed:
		out = outwardEvent{id: ev.ID, file: ev.File, typ: event.FileDeleted}
		data = event.FileDeletedData{File: fileOf(ev.File), Reason: event.Reason(ev.Reason), DeleteTime: ev.File.DeletedAt}
	default:
		return out, false, nil
	}
	payload, err := json.Marshal(event.Message[any]{Type: out.typ, Timestamp: ev.OccurredAt().UTC(), Data: data})
	out.payload = payload
	return out, true, err
}

func fileOf(s file.State) event.File {
	user := s.Uploader
	if user == file.Backend {
		user = ""
	}
	return event.File{
		AppID: s.App, Key: s.Key, Uploader: s.Uploader, UserID: user, Purpose: s.Purpose, Name: s.Name, ContentType: s.ContentType,
		Size: s.Size, SHA256: s.SHA256, CompleteTime: s.CompletedAt, ExpireTime: s.ExpiresAt,
	}
}
