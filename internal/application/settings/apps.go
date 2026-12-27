package settings

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/luminyra/conf/stored"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/errs"
	"github.com/luminyra/wake"
	ward "github.com/luminyra/ward/sdk"
)

// ValidAppID reports whether id can be that of an app, which begins the names of
// its files in the storage.
func ValidAppID(id string) bool { return file.ValidTerm(id) }

// CreateApp adds an app of ward to those that crate serves, without a purpose
// and with the default limits.
type CreateApp struct{ App string }

// Validate checks the ID.
func (c CreateApp) Validate() error {
	if !ValidAppID(c.App) {
		return file.Invalid("app_id", "Give the app's ID at ward: up to 64 letters, digits and ._-.")
	}
	return nil
}

type createApp struct{ s *Service }

func (h createApp) Handle(ctx context.Context, c CreateApp) (App, error) {
	revision, err := h.s.Store.Touch(ctx)
	if err != nil {
		return App{}, err
	}
	return h.s.AddApp(ctx, App{ID: c.App, Enabled: true, Limits: DefaultLimits, Revision: revision})
}

// AddApp stores a new app, in the transaction of ctx, which has touched the
// settings and set the app's Revision.
func (s *Service) AddApp(ctx context.Context, a App) (App, error) {
	if a.ID == s.ConsoleApp {
		return App{}, file.Invalid("app_id", "Operators of crate sign in to this app, so crate cannot serve it: its backend could make its users operators.")
	}
	switch _, err := s.Store.App(ctx, a.ID); {
	case err == nil:
		return App{}, file.ErrAppExists
	case !errors.Is(err, file.ErrUnknownApp):
		return App{}, err
	}
	a = a.noted()
	a.CreateTime = s.now()
	a.UpdateTime = a.CreateTime
	if err := s.Store.AddApp(ctx, a); err != nil {
		return App{}, err
	}
	return a, s.record(ctx, a.ID, actionCreateApp, ofApp, a.ID, nil)
}

// CreateApp adds an app, once ward says that it has it.
func (s *Service) CreateApp(ctx context.Context, c CreateApp) (App, error) {
	if err := c.Validate(); err != nil {
		return App{}, err
	}
	if s.Ward != nil && c.App != s.ConsoleApp {
		has, err := s.Ward.Has(ctx, c.App)
		if err != nil {
			return App{}, fmt.Errorf("%w: %w", file.ErrWardUnavailable, err)
		}
		if !has {
			return App{}, file.Invalid("app_id", "ward has no app with this ID.")
		}
	}
	return changed(ctx, s, s.useCases().createApp, c)
}

// UpdateApp replaces the rules of an app that was read at Revision, else it is
// file.ErrSettingsChanged.
type UpdateApp struct {
	App      string
	Revision int64
	Enabled  bool
	Rules
}

// Validate checks the rules.
func (c UpdateApp) Validate() error { return c.Rules.Validate() }

type updateApp struct{ s *Service }

func (h updateApp) Handle(ctx context.Context, c UpdateApp) (App, error) {
	s := h.s
	a, revision, err := s.change(ctx, c.App)
	if err != nil {
		return App{}, err
	}
	if a.Revision != c.Revision {
		return App{}, file.ErrSettingsChanged
	}
	if err := s.usable(ctx, a, c.Rules); err != nil {
		return App{}, err
	}
	fields := c.differing(a.Rules)
	if a.Enabled != c.Enabled {
		fields = append(fields, "enabled")
	}
	if len(fields) == 0 && a.Problem == nil {
		return a, nil
	}
	a.Enabled, a.Rules, a.Problem = c.Enabled, c.Rules, nil
	return s.saveApp(ctx, a, revision, actionUpdateApp, map[string]any{"fields": strings.Join(fields, ", "), "enabled": a.Enabled})
}

// change returns an app for a change of it or of what it has, with others kept
// from changing any settings, and uploads to the app from being admitted, until
// the transaction of ctx ends, and the revision
// that the change makes.
func (s *Service) change(ctx context.Context, id string) (App, int64, error) {
	revision, err := s.Store.Touch(ctx)
	if err != nil {
		return App{}, 0, err
	}
	a, err := s.Store.Hold(ctx, id)
	return a, revision, err
}

func (s *Service) saveApp(ctx context.Context, a App, revision int64, action string, attrs map[string]any) (App, error) {
	if a.Problem != nil {
		// Saving the row would write over what is there to be repaired.
		return App{}, file.Invalid("app_id", "The settings of the app cannot be read. Save them anew first.")
	}
	a = a.noted()
	a.Revision, a.UpdateTime = revision, s.now()
	if err := s.Store.SaveApp(ctx, a); err != nil {
		return App{}, err
	}
	return a, s.record(ctx, a.ID, action, ofApp, a.ID, attrs)
}

// Supported checks what rules need of crate's configuration.
func (s *Service) Supported(r Rules) error {
	for _, p := range r.Purposes {
		if p.Bucket != "" && !slices.Contains(s.Buckets, p.Bucket) {
			return file.Invalid("purposes", "The purpose "+p.Name+": the bucket "+p.Bucket+" is not one that storage.bucket and storage.buckets of crate's configuration list.")
		}
		if len(p.Variants) > 0 && !s.Imgproxy {
			return file.Invalid("purposes", "The purpose "+p.Name+": variants need an imgproxy, which crate's configuration does not have.")
		}
	}
	return nil
}

// usable checks that next fits crate's configuration and the files that a has.
// It goes by the purposes that the files name, and not by the rules of before,
// which may be unreadable.
func (s *Service) usable(ctx context.Context, a App, next Rules) error {
	if err := s.Supported(next); err != nil {
		return err
	}
	used, err := s.Store.PurposesUsed(ctx, a.ID)
	if err != nil {
		return err
	}
	var gone, opened []string
	for _, name := range used {
		p, ok := next.purpose(name)
		switch {
		case !ok:
			gone = append(gone, name)
		case p.Downloads == file.ToApp && a.private(name):
			opened = append(opened, name)
		}
	}
	refuse := func(names []string, one, more string) error {
		list := strings.Join(names, ", ")
		message := "The purpose " + list + " " + one
		if len(names) > 1 {
			message = "The purposes " + list + " " + more
		}
		return errs.Wrap(file.ErrPurposeInUse, message, file.Field.Attr("purposes"), errs.Public.Attr(message))
	}
	switch {
	case len(gone) > 0:
		return refuse(gone, "has files, so it can be neither removed nor renamed. Close it instead: it takes no more files then.",
			"have files, so they can be neither removed nor renamed. Close them instead: they take no more files then.")
	case len(opened) > 0:
		return refuse(opened, "has files that only the backend could give out, which everyone in the app who holds a key could read then. Make another purpose for files that the app may read.",
			"have files that only the backend could give out, which everyone in the app who holds a key could read then. Make other purposes for files that the app may read.")
	}
	return nil
}

// private reports whether the files of a purpose were for the backend alone, or
// may have been, as when that is not known.
func (a App) private(name string) bool {
	p, ok := a.purpose(name)
	return a.Private == nil || slices.Contains(a.Private, name) || ok && p.Downloads != file.ToApp
}

// noted returns a with what Private says of its Rules.
func (a App) noted() App {
	a.Private = []string{}
	for _, p := range a.Purposes {
		if p.Downloads != file.ToApp {
			a.Private = append(a.Private, p.Name)
		}
	}
	return a
}

// UpdateApp replaces the rules of an app.
func (s *Service) UpdateApp(ctx context.Context, c UpdateApp) (App, error) {
	return changed(ctx, s, s.useCases().updateApp, c)
}

// SetWardKey sets the key with which crate asks ward who of the app's users was
// deleted, or removes it when Key is empty.
type SetWardKey struct{ App, Key string }

// Validate checks that it looks like a key of ward's.
func (c SetWardKey) Validate() error {
	if c.Key != "" && (!strings.HasPrefix(c.Key, "sk_") && !strings.HasPrefix(c.Key, "rk_") || len(c.Key) > 256 ||
		strings.ContainsFunc(c.Key, func(r rune) bool { return r <= ' ' || r > '~' })) {
		return file.Invalid("key", "Give one of the app's secret keys at ward, which start with rk_ or sk_.")
	}
	return nil
}

type setWardKey struct{ s *Service }

func (h setWardKey) Handle(ctx context.Context, c SetWardKey) (App, error) {
	a, revision, err := h.s.change(ctx, c.App)
	if err != nil {
		return App{}, err
	}
	if err := a.SealWardKey(h.s.Secrets, c.Key); err != nil {
		return App{}, err
	}
	return h.s.saveApp(ctx, a, revision, actionWardKey, map[string]any{"set": c.Key != ""})
}

const wardKey = "ward_key"

// WardKeyBinding is what the ward key of app is sealed with.
func WardKeyBinding(app string) string { return stored.Binding("ward", app) }

// SealWardKey sets the ward key of a, whose ID must be set.
func (a *App) SealWardKey(sealer stored.Sealer, key string) error {
	secrets := map[string]string{}
	if key != "" {
		secrets[wardKey] = key
	}
	v, err := stored.Seal(sealer, WardKeyBinding(a.ID), nil, secrets)
	a.WardKey, a.WardKeyHint = v.Sealed, v.Hints[wardKey]
	return err
}

// SealedWardKey is the ward key as values that are stored. It goes to ward
// alone, whose address is in crate's configuration, so that there is nothing
// else to bind it to.
func (a App) SealedWardKey() stored.Values { return stored.Values{Sealed: a.WardKey} }

// OpenWardKey returns the ward key, empty without one, or stored.ErrSealed.
func (a App) OpenWardKey(sealer stored.Sealer) (string, error) {
	values, err := a.SealedWardKey().Secrets(sealer, WardKeyBinding(a.ID))
	return values[wardKey], err
}

// SetWardKey sets the ward key of an app, once ward says that it is one of the
// app's: to the key of another app, every user would be deleted.
func (s *Service) SetWardKey(ctx context.Context, c SetWardKey) (App, error) {
	c.Key = strings.TrimSpace(c.Key)
	if err := c.Validate(); err != nil {
		return App{}, err
	}
	if _, err := s.Store.App(ctx, c.App); err != nil {
		return App{}, err
	}
	if c.Key != "" && s.Ward != nil {
		ok, err := s.Ward.CheckKey(ctx, c.App, c.Key)
		if err != nil {
			return App{}, fmt.Errorf("%w: %w", file.ErrWardUnavailable, err)
		}
		if !ok {
			return App{}, file.Invalid("key", "ward does not take this as a secret key of the app.")
		}
	}
	return changed(ctx, s, s.useCases().setWardKey, c)
}

// DeleteApp deletes an app that has never been used, with its keys and webhook.
// One that has is file.ErrAppInUse: its files must go when ward deletes those who
// uploaded them.
type DeleteApp struct{ App string }

type deleteApp struct{ s *Service }

func (h deleteApp) Handle(ctx context.Context, c DeleteApp) (struct{}, error) {
	a, _, err := h.s.change(ctx, c.App)
	if err != nil {
		return struct{}{}, err
	}
	used, err := h.s.Store.AppUsed(ctx, a.ID)
	if err != nil {
		return struct{}{}, err
	}
	if used {
		return struct{}{}, file.ErrAppInUse
	}
	if err := h.s.Store.DeleteApp(ctx, a.ID); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.s.record(ctx, a.ID, actionDeleteApp, ofApp, a.ID, nil)
}

// DeleteApp deletes an app that has never been used.
func (s *Service) DeleteApp(ctx context.Context, app string) error {
	_, err := changed(ctx, s, s.useCases().deleteApp, DeleteApp{App: app})
	return err
}

// appGone deletes an app that ward deleted, used or not, if crate serves it.
type appGone struct{ App string }

type appGoneHandler struct{ s *Service }

func (h appGoneHandler) Handle(ctx context.Context, c appGone) (struct{}, error) {
	a, _, err := h.s.change(ctx, c.App)
	if errors.Is(err, file.ErrUnknownApp) {
		return struct{}{}, nil
	}
	if err != nil {
		return struct{}{}, err
	}
	if err := h.s.Store.DeleteApp(ctx, a.ID); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.s.record(ctx, a.ID, actionDeleteApp, ofApp, a.ID, nil)
}

// AppGone deletes an app that ward deleted, and all that is kept of it: first
// the app with its keys and settings, after which nothing of it is served or
// uploaded, and then its files, those of purposes that keep the files of deleted
// uploaders too, batch rows at a time. The clean-up removes them from the
// storage. A run that ends early leaves the rest to the next, which finds it also
// without the app. It tells nobody, as there is no backend left to tell.
func (s *Service) AppGone(ctx context.Context, app string, batch int) error {
	if !ValidAppID(app) || app == s.ConsoleApp {
		return nil
	}
	ctx = wake.WithOrigin(ctx, wake.Origin{Actor: wake.SystemActor("ward")})
	if _, err := changed(ctx, s, s.useCases().appGone, appGone{App: app}); err != nil {
		return err
	}
	for {
		if n, err := s.Store.EmptyApp(ctx, app, s.now(), batch); err != nil || n == 0 {
			return err
		}
	}
}

// Apps lists the apps by ID.
func (s *Service) Apps(ctx context.Context) ([]App, error) { return s.Store.Apps(ctx) }

// App returns an app, or file.ErrUnknownApp.
func (s *Service) App(ctx context.Context, id string) (App, error) { return s.Store.App(ctx, id) }

// Profiles returns the names and icons of apps at ward, by ID.
func (s *Service) Profiles(ctx context.Context, ids ...string) map[string]ward.AppProfile {
	if s.Ward != nil {
		return s.Ward.Profiles(ctx, ids...)
	}
	out := map[string]ward.AppProfile{}
	for _, id := range ids {
		out[id] = ward.AppProfile{AppID: id, Name: id}
	}
	return out
}
