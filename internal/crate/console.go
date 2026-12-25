package crate

import (
	"cmp"
	"maps"
	"net/url"
	"slices"

	"github.com/luminyra/crate/internal/application/console"
	"github.com/luminyra/crate/internal/domain/file"
)

// consoleApps returns what the console shows of each app: its purposes and
// limits, without a key or another secret.
func (c *Config) consoleApps() []console.App {
	var out []console.App
	for _, a := range c.Apps {
		app := console.App{ID: a.ID, Name: cmp.Or(a.Name, a.ID), Limits: file.Limits{Uploads: a.Limits.DailyUploads, Bytes: a.Limits.DailyBytes}}
		if a.Webhook.Enabled {
			// The path or the query of the URL may hold a secret.
			if u, err := url.Parse(a.Webhook.URL); err == nil {
				app.WebhookHost = u.Host
			}
		}
		for _, x := range a.Purposes {
			p := console.Purpose{Purpose: x.domain()}
			for _, name := range slices.Sorted(maps.Keys(x.Variants)) {
				v := x.Variants[name]
				p.Made = append(p.Made, console.Variant{Name: name, Resize: v.Resize, Width: v.Width, Height: v.Height, Format: v.Format, Quality: v.Quality})
			}
			app.Purposes = append(app.Purposes, p)
		}
		out = append(out, app)
	}
	return out
}
