// Package settings is the use cases of what operators set up through the
// operators' API: which apps of ward crate serves and by which rules, the keys
// of their backends, and their webhooks. All of it is in the
// database, and a change holds for every replica within about a second; package
// live keeps what the rest of crate works with.
//
// The secrets among them are sealed before they are stored. They can be used
// and replaced, but not read back: what is shown of one is its hint.
package settings

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/luminyra/conf/stored"
	"github.com/luminyra/crate/internal/application/audit"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/wake"
	ward "github.com/luminyra/ward/sdk/go"
	"github.com/luminyra/writ"
)

// App is an app of ward that crate serves.
type App struct {
	// ID is the app's ID at ward, the aud of its access tokens.
	ID string
	// Enabled says that its backends and users may call. What crate keeps of
	// one that is off stays, and goes with its users.
	Enabled bool
	Rules
	// Private are the purposes whose files were for the backend alone when the
	// Rules were saved last, also while these cannot be read. Nil is not known.
	Private []string
	// WardKey is one of the app's secret keys at ward, sealed, with which
	// "crate user delete" asks who was deleted, and WardKeyHint its end.
	WardKey, WardKeyHint string
	// Revision is that of all settings when the app was changed last.
	Revision               int64
	CreateTime, UpdateTime time.Time
	// Problem, when not nil, is why the Rules cannot be used as they are
	// stored. The rest of the app is as it says.
	Problem error
}

// Key is a key of an app's backends.
type Key struct {
	ID, App, Name string
	// Digest is the SHA-256 of the key, in hex, and Hint its end.
	Digest, Hint string
	CreateTime   time.Time
	CreatedBy    string
}

// Webhook is where the events of an app go.
type Webhook struct {
	App     string
	Enabled bool
	stored.Values
	Revision   int64
	UpdateTime time.Time
	// Problem, when not nil, is why it cannot be read.
	Problem error
}

// Binding is what the secrets of w are sealed with, so that they open nowhere
// else.
func (w Webhook) Binding() string {
	return stored.Binding("webhook", w.App, strconv.FormatInt(w.Revision, 10))
}

// ErrUnreadable marks settings that the database has in a form that this
// version of crate cannot use, such as after a change by hand.
var ErrUnreadable = errors.New("the stored settings cannot be used")

// Everything is all that crate works with. What cannot be used is there, with
// its Problem.
type Everything struct {
	Apps     []App
	Keys     []Key
	Webhooks []Webhook
}

// Store keeps the settings. All of its writes happen in a transaction that
// called Touch first.
type Store interface {
	Tx(ctx context.Context, fn func(ctx context.Context) error) error
	// Touch counts up the revision of all settings and returns it, and keeps
	// others from changing any until the transaction of ctx ends.
	Touch(ctx context.Context) (int64, error)
	// Revision returns the revision of all settings.
	Revision(ctx context.Context) (int64, error)
	// Everything returns all settings as of one moment.
	Everything(ctx context.Context) (Everything, error)

	// Apps lists the apps by ID.
	Apps(ctx context.Context) ([]App, error)
	// App returns an app, or file.ErrUnknownApp.
	App(ctx context.Context, id string) (App, error)
	// Hold is App for a change of it. Until the transaction ends, nobody uploads
	// to the app, and what was being admitted has been.
	Hold(ctx context.Context, id string) (App, error)
	AddApp(ctx context.Context, a App) error
	SaveApp(ctx context.Context, a App) error
	// DeleteApp deletes an app with its keys and webhook.
	DeleteApp(ctx context.Context, id string) error
	// AppUsed reports whether something is kept of anyone who uploaded to the
	// app, and PurposesUsed lists the purposes that have files, pending ones
	// included.
	AppUsed(ctx context.Context, id string) (bool, error)
	PurposesUsed(ctx context.Context, app string) ([]string, error)
	// EmptyApp deletes what is kept of an app that DeleteApp deleted, up to limit
	// rows at a time, and returns how many it did. Its files are marked as deleted
	// at now, for the clean-up to remove them from the storage.
	EmptyApp(ctx context.Context, id string, now time.Time, limit int) (int, error)

	// Keys lists the keys of an app, the oldest first.
	Keys(ctx context.Context, app string) ([]Key, error)
	AddKey(ctx context.Context, k Key) error
	// DeleteKey deletes a key and returns it, or file.ErrUnknownKey.
	DeleteKey(ctx context.Context, app, id string) (Key, error)

	// Webhook returns the webhook of an app, or file.ErrNoWebhook. PutWebhook
	// stores one in the place of any before.
	Webhook(ctx context.Context, app string) (Webhook, error)
	PutWebhook(ctx context.Context, w Webhook) error
	DeleteWebhook(ctx context.Context, app string) error
}

// Ward is what the use cases ask of ward, as *apps.Directory of ward's SDK.
type Ward interface {
	Profiles(ctx context.Context, ids ...string) map[string]ward.AppProfile
	Has(ctx context.Context, id string) (bool, error)
	CheckKey(ctx context.Context, id, key string) (bool, error)
}

// Endpoints knows what the settings of a webhook mean.
type Endpoints interface {
	// Shape says which settings there are, and which are secrets.
	Shape() stored.Shape
	// Check reports what is wrong with values, secrets among them, as an error
	// matching file.ErrInvalid that shows no value.
	Check(values map[string]string) error
}

// Service is the use cases.
type Service struct {
	Store     Store
	Secrets   stored.Sealer
	Endpoints Endpoints
	Ward      Ward
	// ConsoleApp is the app that operators sign in to, which cannot be one of
	// those that crate serves: its backend could make its users operators.
	ConsoleApp string
	// Buckets are those that a purpose may use, the default one first, and
	// Imgproxy says that there is one to make variants.
	Buckets  []string
	Imgproxy bool
	// Changed, when set, is called after each committed change.
	Changed func(ctx context.Context)
	Audit   audit.Recorder
	// Layers are the outermost layers of every use case, and Commit runs each
	// in a transaction. Nil runs it in one of the Store.
	Layers []writ.Layer
	Commit writ.Layer
	// Now is the clock. Nil means time.Now.
	Now func() time.Time

	once sync.Once
	uc   useCases
}

type useCases struct {
	createApp     writ.Command[CreateApp, App]
	updateApp     writ.Command[UpdateApp, App]
	setWardKey    writ.Command[SetWardKey, App]
	deleteApp     writ.Command[DeleteApp, struct{}]
	appGone       writ.Command[appGone, struct{}]
	createKey     writ.Command[CreateKey, NewKey]
	revokeKey     writ.Command[RevokeKey, struct{}]
	saveWebhook   writ.Command[SaveWebhook, Webhook]
	deleteWebhook writ.Command[DeleteWebhook, struct{}]
}

func (s *Service) useCases() *useCases {
	s.once.Do(func() {
		commit := s.Commit
		if commit == nil {
			commit = writ.Transaction(s.Store)
		}
		layers := append(slices.Clone(s.Layers), writ.Validate(), commit)
		s.uc = useCases{
			createApp:     writ.NewCommand("settings.CreateApp", createApp{s}, layers...),
			updateApp:     writ.NewCommand("settings.UpdateApp", updateApp{s}, layers...),
			setWardKey:    writ.NewCommand("settings.SetWardKey", setWardKey{s}, layers...),
			deleteApp:     writ.NewCommand("settings.DeleteApp", deleteApp{s}, layers...),
			appGone:       writ.NewCommand("settings.AppGone", appGoneHandler{s}, layers...),
			createKey:     writ.NewCommand("settings.CreateKey", createKey{s}, layers...),
			revokeKey:     writ.NewCommand("settings.RevokeKey", revokeKey{s}, layers...),
			saveWebhook:   writ.NewCommand("settings.SaveWebhook", saveWebhook{s}, layers...),
			deleteWebhook: writ.NewCommand("settings.DeleteWebhook", deleteWebhook{s}, layers...),
		}
	})
	return &s.uc
}

// changed runs a command and, once it has committed, says so.
func changed[C, R any](ctx context.Context, s *Service, command writ.Command[C, R], c C) (R, error) {
	r, err := command.Handle(ctx, c)
	if err == nil && s.Changed != nil {
		s.Changed(ctx)
	}
	return r, err
}

func (s *Service) now() time.Time {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	return now().UTC().Truncate(time.Microsecond)
}

// The actions and the types of resources of the audit log.
const (
	actionCreateApp     = "app.create"
	actionUpdateApp     = "app.update"
	actionWardKey       = "app.ward_key"
	actionDeleteApp     = "app.delete"
	actionCreateKey     = "key.create"
	actionRevokeKey     = "key.revoke"
	actionSaveWebhook   = "webhook.save"
	actionDeleteWebhook = "webhook.delete"

	ofApp, ofKey, ofWebhook = "app", "key", "webhook"
)

// record records what was changed, with the names of settings and none of their
// values.
func (s *Service) record(ctx context.Context, app, action, kind, id string, attrs map[string]any) error {
	if s.Audit == nil {
		return nil
	}
	_, err := s.Audit.Record(ctx, wake.Event{Stream: app, Action: action, Resource: wake.Resource{Type: kind, ID: id}, Outcome: wake.Success, Attrs: attrs})
	return err
}

// refused returns err as an operator is told of it, if it says what is wrong
// with a setting.
func refused(err error) error {
	if bad, ok := errors.AsType[*stored.Error](err); ok {
		return file.Invalid(bad.Setting, bad.Message)
	}
	return err
}
