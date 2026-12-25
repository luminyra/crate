// Package endpoints knows what the settings of an app's webhook mean, and which
// addresses crate may post to: webhooks are set up by operators while crate
// runs, who could otherwise have it call what only crate can reach.
package endpoints

import (
	"net/http"
	"net/netip"
	"net/url"
	"slices"

	"github.com/luminyra/conf/stored"
	"github.com/luminyra/crate/event"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/hail"
	"github.com/luminyra/trans/client"
)

// Webhook is the settings of a webhook.
type Webhook struct {
	// URL is where crate posts. It is a secret because its path or query may
	// hold one.
	URL string `toml:"url" secret:"true"`
	// Secret signs each request, as Standard Webhooks describes: a whsec_
	// secret. PreviousSecret signs too, while the endpoint moves from it.
	Secret         string `toml:"secret" secret:"true"`
	PreviousSecret string `toml:"previous_secret" secret:"true"`
	// Events are the event types the endpoint takes, such as file.deleted or
	// file.*. Empty is all of them.
	Events []string `toml:"events"`
}

var shape = stored.ShapeOf[Webhook]()

// Endpoints checks and opens webhooks.
type Endpoints struct{ guard *client.Guard }

// New returns the endpoints, which may be in the internal networks of allow.
func New(allow []netip.Prefix) (*Endpoints, error) {
	guard, err := client.NewGuard(client.GuardConfig{Allow: allow, MaxRedirects: -1})
	if err != nil {
		return nil, err
	}
	return &Endpoints{guard: guard}, nil
}

// Client is what posts webhooks. It follows no redirect, and refuses an address
// in an internal network when it connects.
func (e *Endpoints) Client() *http.Client {
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.MaxIdleConnsPerHost = hail.DefaultInFlight
	return e.guard.Client(base)
}

// Shape says which settings a webhook has, and which of them are secrets.
func (e *Endpoints) Shape() stored.Shape { return shape }

// Check reports the first thing wrong with values, without showing any.
func (e *Endpoints) Check(values map[string]string) error {
	_, err := e.Open(values)
	return err
}

// Open returns the endpoint that values describe.
func (e *Endpoints) Open(values map[string]string) (hail.Endpoint, error) {
	var w Webhook
	if err := stored.Fill(&w, values); err != nil {
		return hail.Endpoint{}, file.Invalid("settings", "The settings of the webhook cannot be read.")
	}
	u, err := url.Parse(w.URL)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return hail.Endpoint{}, file.Invalid("url", "Write a whole http or https URL, such as https://shop.example.com/hooks/crate.")
	}
	if e.guard.CheckURL(u) != nil {
		return hail.Endpoint{}, file.InternalAddress("url")
	}
	out := hail.Endpoint{URL: w.URL, Types: w.Events}
	for _, x := range []struct{ name, value string }{{"secret", w.Secret}, {"previous_secret", w.PreviousSecret}} {
		if x.name == "previous_secret" && x.value == "" {
			continue
		}
		secret, err := hail.ParseSecret(x.value)
		if err != nil {
			return hail.Endpoint{}, file.Invalid(x.name, "Give a webhook secret: whsec_ and at least 16 bytes in base64.")
		}
		out.Secrets = append(out.Secrets, secret)
	}
	for _, t := range w.Events {
		if !slices.ContainsFunc(event.Types, func(known event.Type) bool { return known.Matches(t) }) {
			return hail.Endpoint{}, file.Invalid("events", "Name event types of crate, such as file.deleted, or a prefix such as file.*.")
		}
	}
	return out, nil
}
