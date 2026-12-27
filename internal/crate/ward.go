package crate

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/luminyra/crate/internal/application/settings"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/oteldove"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/event"
	ward "github.com/luminyra/ward/sdk"
	"github.com/luminyra/ward/sdk/apps"
	"github.com/nats-io/nats.go/jetstream"
)

// eraser cleans up after a user or machine of app that ward deleted, as
// *files.Service does.
type eraser interface {
	UploaderDeleted(ctx context.Context, app, uploader string) error
}

// appGone handles ward's event of a deleted app.
type appGone func(ctx context.Context, m event.Message[event.AppData]) error

// emptyBatch is how many rows of a deleted app change at a time.
const emptyBatch = 500

// newAppGone deletes an app, once ward says itself that it is gone.
func newAppGone(c *ioc.Container) appGone {
	set := c.Need[*settings.Service]()
	return c.Need[*apps.Directory]().WhenDeleted(func(ctx context.Context, app string) error { return set.AppGone(ctx, app, emptyBatch) }, c.Need[*slog.Logger]())
}

// deletions act on the users, machines and apps that ward deleted. One that is
// gone never comes back, so neither a repeated event nor the order matters.
func deletions(e eraser, gone appGone) ward.Events {
	return ward.Events{
		App: gone,
		User: func(ctx context.Context, m event.Message[event.UserData]) error {
			if m.Type != event.UserDeleted {
				return nil
			}
			return e.UploaderDeleted(ctx, m.Data.AppID, m.Data.User.UserID)
		},
		Machine: func(ctx context.Context, m event.Message[event.MachineData]) error {
			if m.Type != event.MachineDeleted {
				return nil
			}
			return e.UploaderDeleted(ctx, m.Data.AppID, m.Data.Machine.MachineID)
		},
	}
}

// eventConsumers consume user.deleted, machine.deleted and app.deleted, each
// through a durable that all replicas share. While ward's stream is missing, crate serves
// on without them and subscribes once it is there.
func eventConsumers(cfg WardEvents, js jetstream.JetStream, e eraser, gone appGone, ins *telemetry.Instruments, logger *slog.Logger) ([]srv.Component, error) {
	var out []srv.Component
	for _, t := range []event.Type{event.UserDeleted, event.MachineDeleted, event.AppDeleted} {
		subject := event.Filter(cfg.SubjectPrefix, "", string(t))
		logger := logger.With(slog.String("source", "ward events"), slog.String("subject", subject))
		src, err := dovenats.NewSubscriber(dovenats.Config{JS: js, Stream: cfg.Stream}, dovenats.Subscription{Topic: subject, Group: cfg.Group}, dovenats.SubscriberOptions{Logger: logger})
		if err != nil {
			return nil, fmt.Errorf("ward.events: %w", err)
		}
		out = append(out, srv.Serve("ward "+string(t), ward.NewConsumer(src, deletions(e, gone), dove.ConsumerConfig{
			Concurrency: 2, Logger: logger, Middleware: []dove.Middleware{oteldove.Middleware(ins)},
			// A user's many files take a while. What a timeout cuts short goes on
			// with the next delivery.
			HandlerTimeout: 5 * time.Minute,
			// An event is never given up while its handling fails, such as through
			// an outage of the database: a lost one would leave the files of a
			// deleted user. One that is not JSON is dropped.
			MaxAttempts: math.MaxInt32, Backoff: resil.Retry{Delay: time.Second, MaxDelay: 5 * time.Minute, Jitter: 0.2},
		})))
	}
	return out, nil
}

// webhook serves ward's webhooks with the secrets of the latest configuration,
// and answers 404 without any.
type webhook struct {
	events  ward.Events
	logger  *slog.Logger
	handler atomic.Pointer[http.Handler]
}

// apply switches to the secrets of cfg.
func (h *webhook) apply(cfg WardWebhook) error {
	if !cfg.Configured() {
		h.handler.Store(nil)
		return nil
	}
	next, err := ward.Webhook{Events: h.events, Secrets: cfg.Secrets, AppSecrets: cfg.AppSecrets, Logger: h.logger}.Handler()
	if err != nil {
		return err
	}
	h.handler.Store(&next)
	return nil
}

func (h *webhook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	next := h.handler.Load()
	if next == nil {
		http.NotFound(w, r)
		return
	}
	(*next).ServeHTTP(w, r)
}
