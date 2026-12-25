package crate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/crate/internal/adapter/persistence"
	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/sdk/leavers"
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
	live, err := WatchConfig(flags, o.Lookup, out)
	if err != nil {
		return err
	}
	cfg := *live.Get()
	if !slices.Contains(cfg.AppIDs(), app) {
		return srv.UsageError(fmt.Errorf("crate serves no app %q: name one of apps", app))
	}
	key := cfg.Ward.SecretKeys[app]
	if key == "" {
		return srv.UsageError(fmt.Errorf("asking ward who is still there takes ward.secret_keys.%s", app))
	}
	// The report is for the operator; the log keeps to what goes wrong.
	cfg.Log.Level = slog.LevelWarn
	logger := sl.New(out, cfg.Log, telemetry.LogMiddleware())
	slog.SetDefault(logger)
	c := ioc.New()
	Register(c, live, o, logger)
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		err = errors.Join(err, c.Close(ctx))
	}()
	db, err := c.Resolve[*cask.DB]()
	if err != nil {
		return err
	}
	store := persistence.New(db)
	service, err := c.Resolve[*files.Service]()
	if err != nil {
		return err
	}
	place, err := c.Resolve[membership]()
	if err != nil {
		return err
	}
	ward, client := cfg.Auth.wardOrigin(), (*http.Client)(nil)
	if strings.HasPrefix(ward, strings.TrimSuffix(wardHTTP, "/")) {
		found, err := c.Resolve[wardClient]()
		if err != nil {
			return err
		}
		ward, client = found.Origin, found.Client
	} else if place.identity != nil {
		client = place.identity.HTTPClient("ward")
	}
	// The files of the other purposes stay when their uploader is deleted.
	var goes []string
	for _, p := range cfg.apps()[app].Purposes {
		if !p.KeepDeleted {
			goes = append(goes, p.Name)
		}
	}
	err = leavers.Sweep{
		Ward: ward, App: app, Key: key, Client: client, IDs: ids, Yes: yes, Out: stdout,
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
