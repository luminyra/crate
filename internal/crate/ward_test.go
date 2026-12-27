package crate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/hail"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/event"
	"github.com/nats-io/nats-server/v2/server"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func startNATS(t *testing.T) jetstream.JetStream {
	t.Helper()
	s, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go s.Start()
	if !s.ReadyForConnections(10 * time.Second) {
		t.Fatal("NATS did not start")
	}
	t.Cleanup(func() { s.Shutdown(); s.WaitForShutdown() })
	nc, err := natsgo.Connect(s.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	return js
}

// erasures tells of the uploaders to clean up after, and fails as often as it
// is told.
type erasures struct {
	got   chan string
	fails chan error
}

func (e erasures) UploaderDeleted(_ context.Context, app, uploader string) error {
	select {
	case err := <-e.fails:
		return err
	default:
	}
	e.got <- app + "/" + uploader
	return nil
}

func (e erasures) app(ctx context.Context, m event.Message[event.AppData]) error {
	return e.UploaderDeleted(ctx, m.Data.AppID, "")
}

// body is an event about a user or machine of the app shop.
func body(t *testing.T, typ event.Type, id string) []byte {
	t.Helper()
	var data any = event.UserData{AppID: "shop", User: event.User{UserID: id}}
	if typ == event.MachineDeleted || typ == event.MachineUpdated {
		data = event.MachineData{AppID: "shop", Machine: event.Machine{MachineID: id}}
	}
	if typ == event.AppDeleted {
		data = event.AppData{AppID: "shop"}
	}
	b, err := json.Marshal(event.Message[any]{Type: typ, Timestamp: time.Now(), Data: data})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (e erasures) next(t *testing.T, want string) {
	t.Helper()
	select {
	case got := <-e.got:
		if got != want {
			t.Errorf("cleaned up after %s, want %s", got, want)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("%s was not cleaned up after", want)
	}
}

// ward's deletions arrive over NATS, also when its stream is made later, and a
// failure is tried again.
func TestWardEvents(t *testing.T) {
	js := startNATS(t)
	e := erasures{got: make(chan string, 9), fails: make(chan error, 1)}
	consumers, err := eventConsumers(WardEvents{Stream: "WARD_EVENTS", SubjectPrefix: "ward.events", Group: "crate"}, js, e, e.app, telemetry.New(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	app, err := srv.New(srv.Config{Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	app.Add(consumers...)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	if _, err := js.CreateStream(t.Context(), jetstream.StreamConfig{Name: "WARD_EVENTS", Subjects: []string{"ward.events.>"}}); err != nil {
		t.Fatal(err)
	}
	e.fails <- errors.New("the database is away")
	for _, x := range []struct {
		typ event.Type
		id  string
	}{{event.UserUpdated, "u0"}, {event.UserDeleted, "u1"}} {
		if _, err := js.Publish(t.Context(), event.Subject("", "shop", x.typ), body(t, x.typ, x.id)); err != nil {
			t.Fatal(err)
		}
	}
	e.next(t, "shop/u1")
	if _, err := js.Publish(t.Context(), event.Subject("", "shop", event.MachineDeleted), body(t, event.MachineDeleted, "machine_1")); err != nil {
		t.Fatal(err)
	}
	e.next(t, "shop/machine_1")
	if _, err := js.Publish(t.Context(), event.Subject("", "shop", event.AppDeleted), body(t, event.AppDeleted, "")); err != nil {
		t.Fatal(err)
	}
	e.next(t, "shop/")
}

// The webhook takes what ward signed with the current secrets, and nothing when
// it has none.
func TestWardWebhook(t *testing.T) {
	e := erasures{got: make(chan string, 9), fails: make(chan error, 1)}
	h := &webhook{events: deletions(e, e.app), logger: slog.New(slog.DiscardHandler)}
	shared, shop, blog := hail.NewSecret(), hail.NewSecret(), hail.NewSecret()
	post := func(secret hail.Secret, b []byte) int {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks/ward", bytes.NewReader(b))
		at := time.Now()
		r.Header.Set(hail.HeaderID, "m1")
		r.Header.Set(hail.HeaderTimestamp, strconv.FormatInt(at.Unix(), 10))
		r.Header.Set(hail.HeaderSignature, hail.Sign("m1", at, b, secret))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	user := body(t, event.UserDeleted, "u1")
	if err := h.apply(WardWebhook{}); err != nil {
		t.Fatal(err)
	}
	if code := post(shared, user); code != http.StatusNotFound {
		t.Errorf("without a secret: %d", code)
	}
	if err := h.apply(WardWebhook{Secrets: []string{shared.Encode()}, AppSecrets: map[string][]string{"shop": {shop.Encode()}, "blog": {blog.Encode()}}}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []hail.Secret{shared, shop} {
		if code := post(s, user); code != http.StatusNoContent {
			t.Errorf("signed: %d", code)
		}
		e.next(t, "shop/u1")
	}
	// The secret of one app deletes nobody of another.
	if code := post(blog, user); code != http.StatusUnauthorized {
		t.Errorf("with the secret of another app: %d", code)
	}
	if code := post(shared, body(t, event.MachineUpdated, "machine_1")); code != http.StatusNoContent || len(e.got) != 0 {
		t.Errorf("an update: %d, %d cleaned up after", code, len(e.got))
	}
	e.fails <- errors.New("the database is away")
	if code := post(shared, user); code != http.StatusInternalServerError {
		t.Errorf("a failure: %d", code)
	}
	if err := h.apply(WardWebhook{Secrets: []string{"nope"}}); err == nil {
		t.Error("a malformed secret passes")
	}
}

// A stream deleted while crate runs is made again.
func TestEventsOutliveTheStream(t *testing.T) {
	js := startNATS(t)
	cfg := Events{Stream: "CRATE_TEST", SubjectPrefix: "crate.test", MaxAge: time.Hour}
	p := dovenats.NewStreamPublisher(js, eventStream(cfg))
	m := dove.Message{ID: "e1", Topic: cfg.SubjectPrefix + ".a", Payload: []byte("{}")}
	if err := p.Publish(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if err := js.DeleteStream(t.Context(), cfg.Stream); err != nil {
		t.Fatal(err)
	}
	if err := p.Publish(t.Context(), m); !errors.Is(err, jetstream.ErrNoStreamResponse) {
		t.Fatalf("without a stream: %v", err)
	}
	if err := p.Publish(t.Context(), m); err != nil {
		t.Fatalf("the stream did not come back: %v", err)
	}
}
