package settings

import (
	"context"
	"errors"
	"maps"
	"strings"

	"github.com/luminyra/conf/stored"
	"github.com/luminyra/crate/internal/domain/file"
)

// maxValues bounds the settings of a webhook, in bytes.
const maxValues = 16 << 10

// SaveWebhook replaces the webhook of an app, or sets it up.
type SaveWebhook struct {
	App string
	// Revision is that of the webhook when it was read, 0 for one that is not
	// set up. When it has changed, it is file.ErrSettingsChanged.
	Revision int64
	Enabled  bool
	stored.Change
}

// Validate checks the size of the settings.
func (c SaveWebhook) Validate() error {
	size := 0
	for _, values := range []map[string]string{c.Plain, c.Secrets} {
		for name, value := range values {
			size += len(name) + len(value)
		}
	}
	if size > maxValues {
		return file.Invalid("settings", "The settings are larger than 16 KiB.")
	}
	return nil
}

type saveWebhook struct{ s *Service }

func (h saveWebhook) Handle(ctx context.Context, c SaveWebhook) (Webhook, error) {
	s := h.s
	_, revision, err := s.change(ctx, c.App)
	if err != nil {
		return Webhook{}, err
	}
	now, err := s.webhook(ctx, c.App)
	if err != nil {
		return Webhook{}, err
	}
	if now.Revision != c.Revision {
		return Webhook{}, file.ErrSettingsChanged
	}
	// The address is a secret itself, and what signs the events is never sent:
	// none of the secrets goes to another server because of the others.
	next, err := c.Apply(now.Values, s.Secrets, now.Binding(), s.Endpoints.Shape(), nil)
	if err != nil {
		return Webhook{}, refused(err)
	}
	values := maps.Clone(next.Plain)
	maps.Copy(values, next.Secrets)
	if err := s.Endpoints.Check(values); err != nil {
		return Webhook{}, err
	}
	fields := next.Changed
	if now.Enabled != c.Enabled || now.Revision == 0 {
		fields = append(fields, "enabled")
	}
	if len(fields) == 0 && now.Problem == nil {
		return now, nil
	}
	return s.PutWebhook(ctx, Webhook{App: c.App, Enabled: c.Enabled, Revision: revision}, next.Plain, next.Secrets, fields)
}

// PutWebhook seals and stores a webhook with settings that were checked, in the
// transaction of ctx.
func (s *Service) PutWebhook(ctx context.Context, w Webhook, plain, secrets map[string]string, fields []string) (Webhook, error) {
	var err error
	if w.Values, err = stored.Seal(s.Secrets, w.Binding(), plain, secrets); err != nil {
		return Webhook{}, err
	}
	w.UpdateTime = s.now()
	if err := s.Store.PutWebhook(ctx, w); err != nil {
		return Webhook{}, err
	}
	return w, s.record(ctx, w.App, actionSaveWebhook, ofWebhook, w.App, map[string]any{"fields": strings.Join(fields, ", "), "enabled": w.Enabled})
}

// webhook returns the webhook of an app, one without a revision when it is not
// set up.
func (s *Service) webhook(ctx context.Context, app string) (Webhook, error) {
	w, err := s.Store.Webhook(ctx, app)
	if errors.Is(err, file.ErrNoWebhook) {
		return Webhook{App: app}, nil
	}
	return w, err
}

// SaveWebhook replaces the webhook of an app.
func (s *Service) SaveWebhook(ctx context.Context, c SaveWebhook) (Webhook, error) {
	return changed(ctx, s, s.useCases().saveWebhook, c)
}

// DeleteWebhook deletes the webhook of an app. What waits to be sent to it is
// dropped.
type DeleteWebhook struct{ App string }

type deleteWebhook struct{ s *Service }

func (h deleteWebhook) Handle(ctx context.Context, c DeleteWebhook) (struct{}, error) {
	if _, _, err := h.s.change(ctx, c.App); err != nil {
		return struct{}{}, err
	}
	if _, err := h.s.Store.Webhook(ctx, c.App); err != nil {
		return struct{}{}, err
	}
	if err := h.s.Store.DeleteWebhook(ctx, c.App); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.s.record(ctx, c.App, actionDeleteWebhook, ofWebhook, c.App, nil)
}

// DeleteWebhook deletes the webhook of an app.
func (s *Service) DeleteWebhook(ctx context.Context, app string) error {
	_, err := changed(ctx, s, s.useCases().deleteWebhook, DeleteWebhook{App: app})
	return err
}

// Webhook returns the webhook of an app, with a Revision of 0 when it is not set
// up.
func (s *Service) Webhook(ctx context.Context, app string) (Webhook, error) {
	if _, err := s.Store.App(ctx, app); err != nil {
		return Webhook{}, err
	}
	return s.webhook(ctx, app)
}
