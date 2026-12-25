package crate

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf"
	"github.com/luminyra/conf/stored"
	"github.com/luminyra/crate/internal/adapter/endpoints"
	"github.com/luminyra/crate/internal/adapter/persistence/migrations"
	"github.com/luminyra/crate/internal/application/settings"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/errs"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/wake"
)

// What a configuration file held before the apps moved to the database. Only
// crate import reads it.

type legacyConfig struct {
	Apps []legacyApp `toml:"apps"`
	Ward struct {
		SecretKeys map[string]string `toml:"secret_keys"`
	} `toml:"ward"`
	Webhooks struct {
		AllowPrivateNetworks bool `toml:"allow_private_networks"`
	} `toml:"webhooks"`
}

type legacyApp struct {
	ID       string          `toml:"id"`
	Name     string          `toml:"name"`
	Keys     []string        `toml:"keys"`
	Purposes []legacyPurpose `toml:"purposes"`
	Limits   struct {
		DailyUploads int64 `toml:"daily_uploads"`
		DailyBytes   int64 `toml:"daily_bytes"`
	} `toml:"limits"`
	Webhook legacyWebhook `toml:"webhook"`
}

type legacyPurpose struct {
	Name              string                   `toml:"name"`
	Uploaders         []string                 `toml:"uploaders"`
	Downloads         string                   `toml:"downloads"`
	Types             map[string]int64         `toml:"types"`
	Retention         time.Duration            `toml:"retention"`
	OnUploaderDeleted string                   `toml:"on_uploader_deleted"`
	Variants          map[string]legacyVariant `toml:"variants"`
}

type legacyVariant struct {
	Resize  string `toml:"resize"`
	Width   int    `toml:"width"`
	Height  int    `toml:"height"`
	Format  string `toml:"format"`
	Quality int    `toml:"quality"`
}

type legacyWebhook struct {
	Enabled bool     `toml:"enabled"`
	URL     string   `toml:"url"`
	Secrets []string `toml:"secrets"`
	Events  []string `toml:"events"`
}

// readLegacy reads what moved out of a configuration file, whose other settings
// are none of its business.
//
// As crate did, it replaces each ${VAR}, and has the only variable
// of what moved go before the file.
func readLegacy(path string, lookup func(string) (string, bool)) (cfg legacyConfig, err error) {
	data, err := os.ReadFile(path) //nolint:gosec // the operator names the file.
	if err != nil {
		return cfg, err
	}
	var all map[string]any
	if err := conf.Expand(toml.Unmarshal, lookup)(data, &all); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	keep := func(from map[string]any, names ...string) map[string]any {
		out := maps.Clone(from)
		maps.DeleteFunc(out, func(name string, _ any) bool { return !slices.Contains(names, name) })
		return out
	}
	moved := keep(all, "apps", "ward", "webhooks")
	for section, name := range map[string]string{"ward": "secret_keys", "webhooks": "allow_private_networks"} {
		if table, ok := moved[section].(map[string]any); ok {
			moved[section] = keep(table, name)
		}
	}
	if data, err = toml.Marshal(moved); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	const private = "CRATE_WEBHOOKS_ALLOW_PRIVATE_NETWORKS"
	if v, ok := lookup(private); ok {
		if cfg.Webhooks.AllowPrivateNetworks, err = strconv.ParseBool(v); err != nil {
			return cfg, errors.New("the environment variable " + private + " must be true or false")
		}
	}
	if len(cfg.Apps) == 0 {
		return cfg, fmt.Errorf("%s has no [[apps]]: there is nothing to import", path)
	}
	return cfg, nil
}

// movedApp is an app as it goes into the database.
type movedApp struct {
	settings.App
	name, wardKey  string
	keys           []string
	hook           bool // whether it has a webhook, turned on or not.
	hookOn         bool
	plain, secrets map[string]string
	notes          []string
}

// move turns the old configuration into what the database holds. Every problem is
// reported, without a secret.
func (c legacyConfig) move(known *endpoints.Endpoints, s *settings.Service) ([]movedApp, error) {
	var problems []error
	seen, used := map[string]bool{}, map[string]bool{}
	var out []movedApp
	for i, a := range c.Apps {
		problem := func(field string, err error) {
			if err != nil {
				problems = append(problems, fmt.Errorf("apps[%d].%s: %s", i, field, public(err)))
			}
		}
		if seen[a.ID] {
			problem("id", errors.New("is listed twice"))
		}
		seen[a.ID] = true
		problem("id", settings.CreateApp{App: a.ID}.Validate())
		x := movedApp{ID: a.ID, Enabled: true, name: a.Name, wardKey: c.Ward.SecretKeys[a.ID],
			Limits: file.Limits{Uploads: a.Limits.DailyUploads, Bytes: a.Limits.DailyBytes}}
		for _, p := range a.Purposes {
			purpose, err := p.purpose()
			problem("purposes", err)
			x.Purposes = append(x.Purposes, purpose)
		}
		problem("rules", x.Validate())
		problem("rules", s.Supported(x.Rules))
		problem("ward key", settings.SetWardKey{App: a.ID, Key: x.wardKey}.Validate())
		for j, k := range a.Keys {
			field := at("keys", j)
			if !strings.HasPrefix(k, settings.KeyPrefix) || len(k) < len(settings.KeyPrefix)+26 {
				problem(field, fmt.Errorf("must be a key that crate key made, starting with %s", settings.KeyPrefix))
			}
			if used[k] {
				problem(field, errors.New("is used twice"))
			}
			used[k] = true
		}
		x.keys = a.Keys
		if len(a.Keys) > settings.MaxKeys {
			problem("keys", fmt.Errorf("must be at most %d", settings.MaxKeys))
		}
		problem("webhook", x.webhook(a.Webhook, known))
		out = append(out, x)
	}
	for app := range c.Ward.SecretKeys {
		if !seen[app] {
			problems = append(problems, fmt.Errorf("ward.secret_keys.%s: is of no app of apps", app))
		}
	}
	return out, errors.Join(problems...)
}

func (p legacyPurpose) purpose() (file.Purpose, error) {
	out := file.Purpose{Name: p.Name, Downloads: file.Access(p.Downloads), Types: p.Types, Retention: p.Retention, KeepDeleted: p.OnUploaderDeleted == "keep"}
	for _, u := range p.Uploaders {
		switch u {
		case "users":
			out.Uploaders.Users = true
		case "machines":
			out.Uploaders.Machines = true
		case "backend":
		default:
			return out, fmt.Errorf("the uploaders of %s must be users, machines or backend", p.Name)
		}
	}
	if x := p.OnUploaderDeleted; x != "" && x != "keep" && x != "delete" {
		return out, fmt.Errorf("on_uploader_deleted of %s must be delete or keep", p.Name)
	}
	for _, name := range slices.Sorted(maps.Keys(p.Variants)) {
		v := p.Variants[name]
		out.Variants = append(out.Variants, file.Variant{Name: name, Resize: v.Resize, Width: v.Width, Height: v.Height, Format: v.Format, Quality: v.Quality})
	}
	return out, nil
}

func (x *movedApp) webhook(w legacyWebhook, known *endpoints.Endpoints) error {
	if w.URL == "" && len(w.Secrets) == 0 && !w.Enabled {
		return nil
	}
	if len(w.Secrets) > 2 {
		return errors.New("has more than two secrets, the current one and the one before; remove those no longer used")
	}
	hook := endpoints.Webhook{URL: w.URL, Events: w.Events}
	for i, s := range w.Secrets {
		if i == 0 {
			hook.Secret = s
		} else {
			hook.PreviousSecret = s
		}
	}
	plain, secrets := stored.Flatten(hook)
	values := maps.Clone(plain)
	maps.Copy(values, secrets)
	if err := known.Check(values); err != nil {
		if w.Enabled {
			return err
		}
		x.notes = append(x.notes, "the webhook was not enabled and is not valid, so it is left out: "+public(err))
		return nil
	}
	x.hook, x.hookOn, x.plain, x.secrets = true, w.Enabled, plain, secrets
	return nil
}

// public returns the message of err for people.
func public(err error) string {
	if message, ok := errs.Public.Outer(err); ok {
		return message
	}
	return err.Error()
}

// describe says what is moved, without a secret.
func (x movedApp) describe(out io.Writer) {
	_, _ = fmt.Fprintf(out, "app %s\n", x.ID)
	if x.name != "" && x.name != x.ID {
		_, _ = fmt.Fprintf(out, "  name       %q is left out: crate shows what ward calls the app\n", x.name)
	}
	var purposes []string
	for _, p := range x.Purposes {
		purposes = append(purposes, p.Name)
	}
	hook := "none"
	if x.hook {
		hook = map[bool]string{true: "on", false: "off"}[x.hookOn]
	}
	for _, line := range [][2]string{
		{"keys", fmt.Sprint(len(x.keys))}, {"ward key", map[bool]string{true: "yes", false: "none"}[x.wardKey != ""]},
		{"purposes", cmp.Or(strings.Join(purposes, ", "), "none")}, {"limits", fmt.Sprintf("%d uploads and %d bytes a day", x.Limits.Uploads, x.Limits.Bytes)},
		{"webhook", hook},
	} {
		_, _ = fmt.Fprintf(out, "  %-10s %s\n", line[0], line[1])
	}
	for _, n := range x.notes {
		_, _ = fmt.Fprintf(out, "  note       %s\n", n)
	}
}

// store writes x in the transaction of ctx, which made the revision.
func (x movedApp) store(ctx context.Context, s *settings.Service, revision int64) error {
	a := x.App
	a.Revision = revision
	if err := a.SealWardKey(s.Secrets, x.wardKey); err != nil {
		return err
	}
	if _, err := s.AddApp(ctx, a); err != nil {
		return err
	}
	for i, k := range x.keys {
		if _, err := s.AddKey(ctx, a.ID, at("keys", i), k); err != nil {
			return err
		}
	}
	if x.hook {
		fields := slices.Sorted(maps.Keys(x.plain))
		fields = append(fields, slices.Sorted(maps.Keys(x.secrets))...)
		if _, err := s.PutWebhook(ctx, settings.Webhook{App: a.ID, Enabled: x.hookOn, Revision: revision}, x.plain, x.secrets, fields); err != nil {
			return err
		}
	}
	return nil
}

const importUsage = "usage: crate import OLD.toml [-yes] [-config crate.toml]"

// Import moves the apps of an old configuration file into the database that the
// new one names, once. Without -yes it says what it would move and writes
// nothing. args are what follows "crate import".
func Import(ctx context.Context, args []string, o Options, stdout io.Writer) (err error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return srv.UsageError(errors.New(importUsage))
	}
	path, rest := args[0], args[1:]
	yes := func(arg string) bool { return arg == "-yes" || arg == "--yes" }
	write := slices.ContainsFunc(rest, yes)
	rest = slices.DeleteFunc(slices.Clone(rest), yes)
	lookup := o.Lookup
	if lookup == nil {
		lookup = os.LookupEnv
	}
	old, err := readLegacy(path, lookup)
	if err != nil {
		return srv.UsageError(fmt.Errorf("crate import: %w", err))
	}
	out := o.Log
	if out == nil {
		out = os.Stderr
	}
	watched, err := WatchConfig(rest, o.Lookup, out)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return fmt.Errorf("crate import: the new configuration, without [[apps]], ward.secret_keys and webhooks.allow_private_networks and with [secrets]: %w", err)
	}
	// A command is over before a collector would see it, and must not fail
	// because there is none.
	watched.Get().Telemetry = telemetry.Config{}
	cfg := *watched.Get()
	cfg.Log.Level = slog.LevelWarn
	logger := sl.New(out, cfg.Log, telemetry.LogMiddleware())
	slog.SetDefault(logger)
	c := ioc.New()
	Register(c, watched, o, logger)
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		err = errors.Join(err, c.Close(ctx))
	}()
	known, err := c.Resolve[*endpoints.Endpoints]()
	if err != nil {
		return err
	}
	service, err := c.Resolve[*settings.Service]()
	if err != nil {
		return err
	}
	all, err := old.move(known, service)
	if err != nil {
		return srv.UsageError(fmt.Errorf("crate import: %w", err))
	}
	for _, x := range all {
		x.describe(stdout)
	}
	if old.Webhooks.AllowPrivateNetworks {
		_, _ = fmt.Fprintln(stdout, "note: webhooks.allow_private_networks is gone; list the networks that webhooks may be in in webhooks.allow_networks")
	}
	db, err := c.Resolve[*cask.DB]()
	if err != nil {
		return err
	}
	absent := func(ctx context.Context) error {
		have, err := service.Store.Apps(ctx)
		if err != nil {
			return fmt.Errorf("read the apps in the database: %w", err)
		}
		if len(have) > 0 {
			return srv.UsageError(errors.New("the database has apps already; an import is done once, and changes are made through the operators' API"))
		}
		return nil
	}
	if !write {
		if fresh, err := empty(ctx, db); err != nil || fresh {
			if err != nil {
				return fmt.Errorf("crate import: %w", err)
			}
		} else if err := absent(ctx); err != nil {
			return fmt.Errorf("crate import: %w", err)
		}
		_, _ = fmt.Fprintln(stdout, "nothing was written; run this again with -yes to import")
		return nil
	}
	if err := db.Migrate(ctx, migrations.FS); err != nil {
		return err
	}
	ctx = wake.WithOrigin(ctx, wake.Origin{Actor: wake.SystemActor("import")})
	if err := db.Tx(ctx, func(ctx context.Context) error {
		revision, err := service.Store.Touch(ctx)
		if err != nil {
			return err
		}
		if err := absent(ctx); err != nil {
			return err
		}
		for _, x := range all {
			if err := x.store(ctx, service, revision); err != nil {
				return fmt.Errorf("app %s: %s", x.ID, public(err))
			}
		}
		return nil
	}); err != nil {
		return fmt.Errorf("crate import: nothing was written: %w", err)
	}
	_, _ = fmt.Fprintf(stdout, "imported %d apps\n", len(all))
	return nil
}

// empty reports whether crate never ran on the database.
func empty(ctx context.Context, db *cask.DB) (bool, error) {
	return db.Get[bool](ctx, "SELECT to_regclass('settings_revision') IS NULL")
}
