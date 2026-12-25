package outbound

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/luminyra/crate/event"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/envelope"
	"github.com/luminyra/hail"
	"github.com/luminyra/writ"
)

type queue struct{ got []hail.Event }

func (q *queue) Enqueue(_ context.Context, _ *sql.Tx, events ...hail.Event) error {
	q.got = append(q.got, events...)
	return nil
}

func TestEvents(t *testing.T) {
	at := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	st := file.State{
		App: "shop", Key: "u1/K", Uploader: "u1", Purpose: "photo", Name: "a.png", ContentType: "image/png", Size: 3, SHA256: "x",
		CompletedAt: at, ExpiresAt: at.Add(time.Hour), DeletedAt: at.Add(time.Minute),
	}
	q := &queue{}
	e := &Events{Queue: q, Accepts: func(app string, typ event.Type) bool { return app == "shop" && typ == event.FileDeleted }}
	completed := &file.Completed{At: at, ID: "e1", File: st}
	removed := &file.Removed{At: at, ID: "e2", File: st, Reason: file.ByBackend}

	msgs, err := e.Messages(t.Context(), completed)
	if err != nil || len(msgs) != 1 {
		t.Fatal(msgs, err)
	}
	if m := msgs[0]; m.ID != "e1" || m.Topic != "crate.events.shop.file.completed" || m.Key != "shop/u1/K" || m.Headers[event.HeaderType] != "file.completed" ||
		m.Headers[event.HeaderApp] != "shop" || m.Headers[event.HeaderUploader] != "u1" || m.Headers[dove.HeaderContentType] != "application/json" {
		t.Errorf("%+v", m)
	}
	c, err := event.Decode[event.FileCompletedData]("e1", msgs[0].Payload)
	if err != nil || c.Data.AppID != "shop" || c.Data.UserID != "u1" || c.Data.Name != "a.png" || c.Data.SHA256 != "x" || !c.Data.ExpireTime.Equal(st.ExpiresAt) {
		t.Errorf("%+v, %v", c, err)
	}
	if err := e.queue(t.Context(), []writ.Event{completed, removed, &writ.EventMeta{}}); err != nil || len(q.got) != 1 {
		t.Fatal(q.got, err)
	}
	if g := q.got[0]; g.ID != "e2" || g.Tenant != "shop" || g.Key != "u1/K" || g.Type != "file.deleted" {
		t.Errorf("%+v", g)
	}
	d, err := event.Decode[event.FileDeletedData]("e2", q.got[0].Payload)
	if err != nil || d.Data.Reason != event.ByBackend || !d.Data.DeleteTime.Equal(st.DeletedAt) {
		t.Errorf("%+v, %v", d, err)
	}
	// A file of the app itself is no user's.
	st.Uploader = file.Backend
	msgs, err = e.Messages(t.Context(), &file.Completed{At: at, ID: "e3", File: st})
	if err != nil || len(msgs) != 1 {
		t.Fatal(msgs, err)
	}
	if h, err := envelope.HeadOf(msgs[0].Payload); err != nil || h.AppID != "shop" || h.UserID != "" {
		t.Errorf("%+v, %v", h, err)
	}
	if msgs, err := e.Messages(t.Context(), &writ.EventMeta{}); err != nil || msgs != nil {
		t.Error(msgs, err)
	}
}
