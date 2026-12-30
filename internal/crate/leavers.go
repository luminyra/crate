package crate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/luminyra/crate/internal/adapter/live"
	"github.com/luminyra/crate/internal/adapter/persistence"
	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/sdk/go/apps"
	"github.com/luminyra/ward/sdk/go/leavers"
)

// DeleteUsers looks for the users and machines of an app whom ward deleted
// without crate hearing of it, and with -yes deletes what crate keeps of
// them, as the event would have. args are what follows "crate user delete":
// APP [ID...] [-yes] and the flags of the configuration.
func DeleteUsers(ctx context.Context, args []string, o Options, stdout io.Writer) (err error) {
	app, ids, yes, flags, err := leavers.Args(args)
	if err != nil {
		return srv.UsageError(fmt.Errorf("crate user delete: %w", err))
	}
	out := o.Log
	if out == nil {
		out = os.Stderr
	}
	watched, err := WatchConfig(flags, o.Lookup, out)
	if err != nil {
		return err
	}
	// A command is over before a collector would see it, and must not fail
	// because there is none.
	watched.Get().Telemetry = telemetry.Config{}
	cfg := *watched.Get()
	// The report is for the operator; the log keeps to what goes wrong.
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
	store, err := c.Resolve[*persistence.Store]()
	if err != nil {
		return err
	}
	use, err := c.Resolve[*live.Settings]()
	if err != nil {
		return err
	}
	if err := use.Refresh(ctx); err != nil {
		return err
	}
	rules, err := use.App(app)
	if errors.Is(err, file.ErrUnknownApp) {
		return srv.UsageError(fmt.Errorf("crate serves no app %q: name one of those in its database", app))
	}
	if err != nil {
		return err // which files stay is not known.
	}
	stored, err := store.Settings().App(ctx, app)
	if err != nil {
		return err
	}
	ring, err := c.Resolve[*safe.Keyring]()
	if err != nil {
		return err
	}
	key, err := stored.OpenWardKey(ring)
	if err != nil {
		return fmt.Errorf("the ward key of the app %q: %w", app, err)
	}
	if key == "" {
		return srv.UsageError(fmt.Errorf("the app %q has no ward key, without which crate cannot ask ward who is still there: "+
			"set one of the app's secret keys with SetWardKey of the operators' API, and run this again", app))
	}
	service, err := c.Resolve[*files.Service]()
	if err != nil {
		return err
	}
	ward, err := c.Resolve[*apps.Directory]()
	if err != nil {
		return err
	}
	// The files of the other purposes stay when their uploader is deleted.
	var goes []string
	for _, p := range rules.Purposes {
		if !p.KeepDeleted {
			goes = append(goes, p.Name)
		}
	}
	err = leavers.Sweep{
		Ward: ward.URL, App: app, Key: key, Client: ward.Client, IDs: ids, Yes: yes, Out: stdout,
		Known: func(ctx context.Context) ([]string, error) { return store.Uploaders(ctx, app, goes) },
		Describe: func(ctx context.Context, id string) (string, error) {
			n, known, err := store.Kept(ctx, app, id, goes)
			if err == nil && !known {
				err = leavers.ErrUnknown
			}
			return keptWords(n), err
		},
		Delete: func(ctx context.Context, id string) (string, error) {
			n, _, err := store.Kept(ctx, app, id, goes)
			if err != nil {
				return "", err
			}
			return keptWords(n), service.UploaderDeleted(ctx, app, id)
		},
	}.Run(ctx)
	if errors.Is(err, leavers.ErrUsage) {
		return srv.UsageError(err)
	}
	return err
}

const wellKnownKeys = "/.well-known/jwks.json"

// wardOrigin returns where ward serves HTTP: beside the keys at jwks_url,
// which is how crate reaches ward when the issuer is not reachable from it,
// else at the issuer.
func (a Auth) wardOrigin() string {
	if origin, ok := strings.CutSuffix(a.JWKSURL, wellKnownKeys); ok {
		return origin
	}
	return a.Issuer
}

func keptWords(files int) string {
	switch files {
	case 0:
		return "no file, only the right to upload"
	case 1:
		return "1 file"
	}
	return fmt.Sprintf("%d files", files)
}
