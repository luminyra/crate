package event_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/luminyra/crate/event"
)

func TestSubjects(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{event.Subject("", "shop", event.FileCompleted), "crate.events.shop.file.completed"},
		{event.Subject("x", "shop", event.FileDeleted), "x.shop.file.deleted"},
		{event.Subjects("", ""), "crate.events.>"},
		{event.Subjects("x", "shop"), "x.shop.>"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
	if len(event.Types) != 2 {
		t.Error(event.Types)
	}
}

// The JSON of an event is a contract: its fields are flat and in camel case,
// and what does not apply is left out.
func TestBody(t *testing.T) {
	at := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	file := event.File{AppID: "shop", Key: "u1/K", Uploader: "u1", Purpose: "avatar", ContentType: "image/png", Size: 3, CompleteTime: at}
	body, err := json.Marshal(event.Message[event.FileDeletedData]{
		Type: event.FileDeleted, Timestamp: at, Data: event.FileDeletedData{File: file, Reason: event.Expired, DeleteTime: at},
	})
	want := `{"type":"file.deleted","timestamp":"2026-12-24T08:00:00Z","data":{"appId":"shop","key":"u1/K","uploader":"u1","purpose":"avatar",` +
		`"contentType":"image/png","size":3,"completeTime":"2026-12-24T08:00:00Z","reason":"expired","deleteTime":"2026-12-24T08:00:00Z"}}`
	if err != nil || string(body) != want {
		t.Fatalf("%v\n got %s\nwant %s", err, body, want)
	}
	typ, err := event.TypeOf(body)
	if err != nil || typ != event.FileDeleted || !typ.Matches("file.*") {
		t.Fatal(typ, err)
	}
	m, err := event.Decode[event.FileDeletedData]("e1", body)
	if err != nil || m.ID != "e1" || m.Data.Key != "u1/K" || m.Data.Reason != event.Expired || !m.Data.ExpireTime.IsZero() {
		t.Fatal(m, err)
	}
	if _, err := event.TypeOf([]byte("{")); !errors.Is(err, event.ErrMalformed) {
		t.Error(err)
	}
	if _, err := event.Decode[event.FileCompletedData]("e", []byte(`{"data":[]}`)); !errors.Is(err, event.ErrMalformed) {
		t.Error(err)
	}
}
