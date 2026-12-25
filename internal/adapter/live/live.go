// Package live keeps the settings of every app in memory, ready to work with.
// What serves reads nothing else: not the database, and not what an operator is
// changing.
//
// Each replica asks once a second whether the settings have changed, and then
// reads them all. When it cannot, it goes on with those that it has. An app or a
// webhook that cannot be used goes on as it was before, while the others move on.
package live

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"slices"

	"github.com/luminyra/conf/stored"
	"github.com/luminyra/crate/internal/application/console"
	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/application/settings"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/hail"
)

// Source is where the settings are, as settings.Store.
type Source interface {
	Revision(ctx context.Context) (int64, error)
	Everything(ctx context.Context) (settings.Everything, error)
}

// Config is what a Settings needs.
type Config struct {
	Source  Source
	Secrets stored.Sealer
	// Open returns the endpoint that the settings of a webhook describe.
	Open func(values map[string]string) (hail.Endpoint, error)
	// Bucket is that of the purposes that name none.
	Bucket string
	// ConsoleApp is the app that operators sign in to, which is never served.
	ConsoleApp string
	Logger     *slog.Logger
}

// Settings are the settings in use. Its methods are safe for concurrent use.
type Settings struct {
	Config
	*stored.Follower[snapshot]
}

var _ console.Apps = (*Settings)(nil)

// snapshot is the settings as of a revision. It does not change.
type snapshot struct {
	apps map[string]*app
	ids  []string // of all apps, sorted.
	on   []string // of those that are turned on.
	keys map[string]string
}

type app struct {
	settings.App
	// known says that the Rules can be used: they are as stored, or with a
	// Problem those from before.
	known bool
	use   files.App
	hook  *hook
}

// hook is a webhook that is turned on.
type hook struct {
	settings.Webhook // the one that endpoint is of.

	endpoint hail.Endpoint
	usable   bool
	// problem is why the stored one is not in use.
	problem error
}

// New returns settings without an app. Call Refresh before anything is served,
// and Run while crate serves.
func New(cfg Config) *Settings {
	cfg.Logger = cmp.Or(cfg.Logger, slog.Default())
	s := &Settings{Config: cfg}
	s.Follower = &stored.Follower[snapshot]{Revision: cfg.Source.Revision, Logger: cfg.Logger, Load: s.load}
	return s
}

// now returns the settings in use, those of no app before they were loaded.
func (s *Settings) now() *snapshot {
	if now := s.Get(); now != nil {
		return now
	}
	return &snapshot{}
}

func (s *Settings) load(ctx context.Context, old *snapshot) (*snapshot, error) {
	if old == nil {
		old = &snapshot{}
	}
	all, err := s.Source.Everything(ctx)
	if err != nil {
		return nil, err
	}
	next := &snapshot{apps: map[string]*app{}, keys: map[string]string{}}
	for _, stored := range all.Apps {
		if stored.ID == s.ConsoleApp {
			s.Config.Logger.ErrorContext(ctx, "an app is not served: operators sign in to it, and its backend could make its users operators", slog.String("app", stored.ID))
			continue
		}
		next.apps[stored.ID] = s.app(ctx, stored, old.apps[stored.ID])
		next.ids = append(next.ids, stored.ID)
		if stored.Enabled {
			next.on = append(next.on, stored.ID)
		}
	}
	for _, k := range all.Keys {
		if next.apps[k.App] != nil {
			next.keys[k.Digest] = k.App
		}
	}
	for _, w := range all.Webhooks {
		if a := next.apps[w.App]; a != nil && a.Enabled && w.Enabled {
			var before *hook
			if o := old.apps[w.App]; o != nil {
				before = o.hook
			}
			a.hook = s.open(ctx, w, before)
		}
	}
	s.Config.Logger.InfoContext(ctx, "settings in use", slog.Any("apps", next.on))
	return next, nil
}

// app returns an app to work with. One whose rules cannot be used goes on with
// those of before. Without any, it is not served until it is repaired: who may
// upload and download what is not known.
func (s *Settings) app(ctx context.Context, stored settings.App, before *app) *app {
	a := &app{App: stored, known: stored.Problem == nil}
	log := s.Config.Logger.With(slog.String("app", a.ID))
	if a.Problem != nil {
		if before == nil || !before.known {
			log.ErrorContext(ctx, "the settings of an app cannot be used; it is not served", slog.Any("error", a.Problem))
			return a
		}
		a.known, a.Rules = true, before.Rules
		log.ErrorContext(ctx, "the settings of an app cannot be used; those from before stay in use", slog.Any("error", a.Problem))
	}
	a.use = files.App{Revision: a.Revision, Purposes: map[string]file.Purpose{}, Limits: a.Limits}
	for _, p := range a.Purposes {
		p.Bucket = cmp.Or(p.Bucket, s.Bucket)
		a.use.Purposes[p.Name] = p
	}
	return a
}

// open opens a webhook, or returns before if it is of the same settings, or if
// these cannot be used.
func (s *Settings) open(ctx context.Context, w settings.Webhook, before *hook) *hook {
	if before != nil && before.problem == nil && w.Problem == nil && before.Revision == w.Revision && before.Sealed == w.Sealed && maps.Equal(before.Plain, w.Plain) {
		return before
	}
	err := w.Problem
	var endpoint hail.Endpoint
	if err == nil {
		var values map[string]string
		if values, err = w.Open(s.Secrets, w.Binding()); err == nil {
			endpoint, err = s.Open(values)
		}
	}
	if err == nil {
		return &hook{Webhook: w, endpoint: endpoint, usable: true}
	}
	log := s.Config.Logger.With(slog.String("app", w.App), slog.Any("error", err))
	if before != nil && before.usable {
		log.ErrorContext(ctx, "the settings of a webhook cannot be used; those from before stay in use")
		kept := *before
		kept.problem = err
		return &kept
	}
	log.ErrorContext(ctx, "the settings of a webhook cannot be used; its events wait")
	return &hook{Webhook: w, problem: err}
}

// App implements files.Apps.
func (s *Settings) App(id string) (files.App, error) {
	a := s.now().apps[id]
	switch {
	case a == nil:
		return files.App{}, file.ErrUnknownApp
	case !a.known:
		return files.App{}, file.ErrAppUnusable
	}
	return a.use, nil
}

// IDs implements console.Apps.
func (s *Settings) IDs() []string { return slices.Clone(s.now().ids) }

// Serve returns nil when crate serves an app now, file.ErrAppUnusable when it
// cannot, and file.ErrUnknownApp when it does not.
func (s *Settings) Serve(id string) error {
	if a := s.now().apps[id]; a != nil && !a.Enabled {
		return file.ErrUnknownApp
	}
	_, err := s.App(id)
	return err
}

// Key returns the app whose key has the digest.
func (s *Settings) Key(digest string) (app string, ok bool) {
	app, ok = s.now().keys[digest]
	return app, ok
}

// On lists the apps that are turned on.
func (s *Settings) On() []string { return slices.Clone(s.now().on) }

// InUse returns an app with the rules that are in use, which are those from
// before while the stored ones cannot be used. It is false when there are none.
func (s *Settings) InUse(id string) (settings.App, bool) {
	a := s.now().apps[id]
	if a == nil || !a.known {
		return settings.App{}, false
	}
	return a.App, true
}

// WebhookProblem says why the stored webhook of an app is not in use. It is nil
// for one in order.
func (s *Settings) WebhookProblem(id string) error {
	if a := s.now().apps[id]; a != nil && a.hook != nil {
		return a.hook.problem
	}
	return nil
}

// Endpoint returns where the events of an app go. It is hail.ErrNoEndpoint for
// one that has no webhook, whose events are dropped, and another error while
// there is one that cannot be used, for which they wait.
func (s *Settings) Endpoint(_ context.Context, id string) (hail.Endpoint, error) {
	a := s.now().apps[id]
	switch {
	case a == nil || a.hook == nil:
		return hail.Endpoint{}, hail.ErrNoEndpoint
	case !a.hook.usable:
		return hail.Endpoint{}, a.hook.problem
	}
	return a.hook.endpoint, nil
}

// Accepts reports whether the webhook of an app takes events of type t, all of
// them while it cannot be used: which it takes is seen once it can.
func (s *Settings) Accepts(id, t string) bool {
	a := s.now().apps[id]
	return a != nil && a.hook != nil && (!a.hook.usable || a.hook.endpoint.Accepts(t))
}
