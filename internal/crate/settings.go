package crate

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/luminyra/cask"
	"github.com/luminyra/crate/internal/adapter/endpoints"
	"github.com/luminyra/crate/internal/adapter/live"
	"github.com/luminyra/crate/internal/adapter/persistence"
	"github.com/luminyra/crate/internal/application/settings"
	"github.com/luminyra/ioc"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/srv"
	"github.com/luminyra/wake"
	"github.com/luminyra/ward/sdk/go/apps"
	"github.com/luminyra/writ"
)

// registerSettings adds what the apps need: the use cases that change them in
// the database, and the settings in use.
func registerSettings(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*safe.Keyring, error) {
		cfg := c.Need[Config]()
		keys, err := cfg.keyring()
		if err != nil {
			return nil, srv.UsageError(err)
		}
		return keys, nil
	})
	c.Provide(func(c *ioc.Container) (*endpoints.Endpoints, error) {
		return endpoints.New(c.Need[Config]().Webhooks.AllowNetworks)
	})
	c.Provide(func(c *ioc.Container) (*live.Settings, error) {
		cfg := c.Need[Config]()
		return live.New(live.Config{
			Source: c.Need[*persistence.Store]().Settings(), Secrets: c.Need[*safe.Keyring](), Open: c.Need[*endpoints.Endpoints]().Open,
			Bucket: cfg.Storage.Bucket, ConsoleApp: cfg.Console.App, Logger: c.Need[*slog.Logger](),
		}), nil
	})
	c.Provide(func(c *ioc.Container) (*apps.Directory, error) {
		origin, client := wardHTTPSide(c)
		return &apps.Directory{URL: origin, Client: client}, nil
	})
	c.Provide(func(c *ioc.Container) (*settings.Service, error) {
		cfg := c.Need[Config]()
		return &settings.Service{
			Store: c.Need[*persistence.Store]().Settings(), Secrets: c.Need[*safe.Keyring](), Endpoints: c.Need[*endpoints.Endpoints](),
			Ward: c.Need[*apps.Directory](), ConsoleApp: cfg.Console.App, Buckets: cfg.Storage.buckets(), Imgproxy: cfg.Imgproxy.Enabled(), Changed: c.Need[*live.Settings]().Changed,
			Audit: c.Need[*wake.Recorder](), Layers: layers(c), Commit: writ.Transaction(c.Need[*cask.DB]()),
		}, nil
	})
}

// checkBuckets refuses a configuration that does not list every bucket that has
// files: those would be out of reach, and never removed.
func checkBuckets(ctx context.Context, store *persistence.Store, known []string) error {
	astray, err := store.Astray(ctx, known)
	if err != nil || len(astray) == 0 {
		return err
	}
	var list []string
	for _, name := range slices.Sorted(maps.Keys(astray)) {
		list = append(list, fmt.Sprintf("%s (%d)", name, astray[name]))
	}
	return srv.UsageError(fmt.Errorf("storage.buckets: files are in buckets that the configuration does not list, by the number of files: %s; list them again", strings.Join(list, ", ")))
}

// loadSettings seals again what an earlier key sealed, and reads the settings
// for the first time.
func loadSettings(ctx context.Context, store persistence.Settings, keys *safe.Keyring, use *live.Settings, logger *slog.Logger) error {
	sealed, lost, err := store.Reseal(ctx, keys)
	switch {
	case err != nil:
		return err
	case lost > 0:
		logger.ErrorContext(ctx, "stored secrets cannot be opened with the keys of [secrets]; put the key that sealed them in secrets.previous, or enter them again",
			slog.Int("count", lost))
	default:
		logger.InfoContext(ctx, "every stored secret is sealed with the current key")
	}
	if sealed > 0 {
		logger.InfoContext(ctx, "sealed the stored secrets with the current key", slog.Int("count", sealed))
	}
	return use.Refresh(ctx)
}
