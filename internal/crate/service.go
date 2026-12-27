package crate

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/conf"
	adminv1 "github.com/luminyra/crate/api/gen/go/crate/admin/v1"
	cratev1 "github.com/luminyra/crate/api/gen/go/crate/v1"
	"github.com/luminyra/crate/internal/adapter/endpoints"
	"github.com/luminyra/crate/internal/adapter/live"
	"github.com/luminyra/crate/internal/adapter/persistence"
	"github.com/luminyra/crate/internal/adapter/persistence/migrations"
	"github.com/luminyra/crate/internal/application/console"
	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/application/settings"
	"github.com/luminyra/crate/internal/port/rpc"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/hail"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/otelhail"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/obs/oteltrans"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/srv"
	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rest"
	"github.com/luminyra/trans/rpc/mw"
	"github.com/luminyra/ward/sdk/apps"
	"github.com/nats-io/nats.go/jetstream"
)

// Service is the assembled crate process. srv runs it: the internal listener
// first, so that crate answers /livez while it migrates; then the migrations,
// the webhook dispatcher, the clean-up, the event relay, ward's events and the
// API server. The container closes the resources after Run returns.
type Service struct {
	lifecycle *srv.App
	webhook   *webhook
	logger    *slog.Logger
}

// Watch reloads live while the service runs and applies the secrets of ward's
// webhook. A change of any other setting is logged as one that waits for a
// restart; an invalid configuration is logged and not applied. Call Watch
// before Run.
func (s *Service) Watch(live *conf.Live[Config]) {
	live.OnChange(func(_, next *Config) {
		if err := s.webhook.apply(next.Ward.Webhook); err != nil {
			s.logger.Error("configuration not applied", slog.Any("error", err))
			return
		}
		s.logger.Info("configuration reloaded")
	})
	live.OnError(func(err error) {
		if errors.Is(err, conf.ErrRestart) {
			s.logger.Warn("configuration change takes effect after a restart", slog.Any("error", err))
			return
		}
		s.logger.Error("configuration not reloaded; the previous one stays", slog.Any("error", err))
	})
	s.lifecycle.Add(srv.Worker("config", live.Run))
}

// Run serves until ctx ends, then shuts down gracefully.
func (s *Service) Run(ctx context.Context) error { return s.lifecycle.Run(ctx) }

func registerService(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*Service, error) {
		cfg, logger, db := c.Need[Config](), c.Need[*slog.Logger](), c.Need[*cask.DB]()
		service, use := c.Need[*files.Service](), c.Need[*live.Settings]()
		life := cfg.Lifecycle
		life.Logger = logger
		announcer := c.Need[membership]().announcer
		if announcer != nil && life.WithdrawTimeout == 0 {
			// The announcer withdraws the registration before the service
			// drains, within its own timeout.
			life.WithdrawTimeout = cmp.Or(cfg.Discovery.Announce.Timeout, 5*time.Second)
		}
		lifecycle, err := srv.New(life)
		if err != nil {
			return nil, srv.UsageError(err)
		}
		lifecycle.Check("postgres", db.Ping)
		s := &Service{lifecycle: lifecycle, webhook: &webhook{events: deletions(service, newAppGone(c)), logger: logger}, logger: logger}
		if err := s.webhook.apply(cfg.Ward.Webhook); err != nil {
			return nil, srv.UsageError(err)
		}
		if !cfg.hears() {
			logger.Warn("crate does not hear of deleted users: their files stay; set ward.events or ward.webhook")
		}

		addrs := map[string]func() net.Addr{}
		if !cfg.Internal.Disabled {
			internal := lifecycle.InternalServer(cfg.Internal.Addr, map[string]http.Handler{
				"GET /metrics":                  c.Need[*telemetry.Instruments]().PrometheusHandler(),
				"POST " + cfg.Ward.Webhook.Path: loaded(use, s.webhook),
			})
			addrs["internal"] = internal.Addr
			lifecycle.Add(srv.Serve("internal", internal))
		}
		server, err := newServer(c, lifecycle)
		if err != nil {
			return nil, err
		}
		addrs["http"], addrs["grpc"] = server.HTTPAddr, server.GRPCAddr
		dispatcher, err := newDispatcher(c)
		if err != nil {
			return nil, err
		}
		lifecycle.Add(
			srv.Hook("migrations", func(ctx context.Context) error { return db.Migrate(ctx, migrations.FS) }, nil),
			srv.Hook("buckets", func(ctx context.Context) error {
				return checkBuckets(ctx, c.Need[*persistence.Store](), cfg.Storage.buckets())
			}, nil),
			srv.Hook("settings", func(ctx context.Context) error {
				return loadSettings(ctx, c.Need[*persistence.Store]().Settings(), c.Need[*safe.Keyring](), use, logger)
			}, nil),
			srv.Worker("settings-watch", use.Run),
			srv.Serve("webhooks", dispatcher),
			srv.Worker("jobs", newJobs(c).run),
		)
		if err := addNATS(c, lifecycle); err != nil {
			return nil, err
		}
		lifecycle.Add(srv.Serve("server", server))
		if announcer != nil {
			// Last, so that the registration is withdrawn first.
			lifecycle.Add(srv.Serve("announce", announcer))
		}
		started := c.Need[Options]().Started
		lifecycle.Add(srv.Hook("started", func(context.Context) error {
			bound := map[string]net.Addr{}
			for name, addr := range addrs {
				if a := addr(); a != nil {
					bound[name] = a
					logger.Info("listening", slog.String("listener", name), slog.String("address", a.String()))
				}
			}
			logger.Info("serving", slog.Any("apps", use.On()))
			if started != nil {
				started(bound)
			}
			return nil
		}, nil))
		return s, nil
	})
}

// addNATS adds the relay of crate's events and the consumers of ward's, those
// that are enabled.
func addNATS(c *ioc.Container, lifecycle *srv.App) error {
	cfg := c.Need[Config]()
	if !cfg.Events.Enabled && !cfg.Ward.Events.Enabled {
		return nil
	}
	js := c.Need[jetstream.JetStream]()
	if cfg.Events.Enabled {
		lifecycle.Add(srv.Serve("events", newEventRelay(c)))
	}
	if cfg.Ward.Events.Enabled {
		consumers, err := eventConsumers(cfg.Ward.Events, js, c.Need[*files.Service](), newAppGone(c), c.Need[*telemetry.Instruments](), c.Need[*slog.Logger]())
		if err != nil {
			return err
		}
		lifecycle.Add(consumers...)
	}
	return nil
}

// loaded answers 503 until crate knows its apps: the internal listener is up
// before the database is ready, and what is of an unknown app is dropped.
func loaded(use *live.Settings, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if use.Get() == nil {
			w.Header().Set("Retry-After", "5")
			http.Error(w, "starting", http.StatusServiceUnavailable)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// newServer serves crate's API over gRPC and HTTP/JSON.
func newServer(c *ioc.Container, lifecycle *srv.App) (*rest.Server, error) {
	cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
	auth := &rpc.Auth{Apps: c.Need[*live.Settings](), Verifier: c.Need[*apps.Verifier]()}
	id := c.Need[membership]().identity
	var operators *rpc.Operators
	var httpMiddleware []func(http.Handler) http.Handler
	crossOrigin := http.NewCrossOriginProtection()
	if k := cfg.Console; k.App != "" {
		operators = &rpc.Operators{Verifier: c.Need[consoleVerifier]().Verifier, AdminRoles: k.AdminRoles, SettingsRoles: k.SettingsRoles, ViewerRoles: k.ViewerRoles}
		if len(k.CORSOrigins) > 0 {
			httpMiddleware = append(httpMiddleware, consoleCORS(k.CORSOrigins))
		}
		for _, o := range k.CORSOrigins {
			if err := crossOrigin.AddTrustedOrigin(o); err != nil {
				return nil, srv.UsageError(fmt.Errorf("console.cors_origins: %w", err))
			}
		}
	}
	middleware := rpc.Middleware(auth, operators, logger)
	if id != nil {
		// The calling service, such as the gateway, by its certificate or
		// service token, apart from the app or user in authorization.
		middleware = append([]mw.Server{mw.Workload(id.Authenticate)}, middleware...)
		httpMiddleware = append(httpMiddleware, id.HTTP)
		lifecycle.Add(srv.Worker("identity", id.Run))
	}
	server := rest.NewServer(rest.ServerOptions{
		GRPCAddr: cfg.GRPC.Addr, HTTPAddr: cfg.HTTP.Addr, Logger: logger,
		GRPCTLS: id.ServerTLS(), TLSConfig: id.ServerTLS(), HTTPMiddleware: httpMiddleware,
		Middleware:      middleware,
		Gateway:         rest.Options{ForwardHeaders: rpc.ForwardHeaders, CrossOrigin: crossOrigin},
		Ready:           lifecycle.ReadyHandler(),
		Instrumentation: oteltrans.Instrumentation(c.Need[*telemetry.Instruments]()),
		TrustedProxies:  cfg.HTTP.TrustedProxies,
	})
	service := c.Need[*files.Service]()
	if err := cratev1.RegisterFileServiceTrans(server.Gateway(), &rpc.Files{Service: service, Auth: auth}); err != nil {
		return nil, err
	}
	if operators != nil {
		admin := &rpc.Admin{Console: c.Need[*console.Service](), Files: service, Settings: c.Need[*settings.Service](), Live: c.Need[*live.Settings]()}
		if err := adminv1.RegisterAdminServiceTrans(server.Gateway(), admin); err != nil {
			return nil, err
		}
	}
	err := cratev1.RegisterBackendServiceTrans(server.Gateway(), &rpc.Backend{Service: service, Auth: auth})
	return server, err
}

// consoleCORS lets pages of origins call AdminService, and nothing else of
// crate's.
func consoleCORS(origins []string) func(http.Handler) http.Handler {
	cors := trans.CORS(trans.CORSConfig{
		AllowedOrigins: origins, AllowedMethods: []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete},
		AllowedHeaders: []string{"Authorization", "Content-Type"}, MaxAge: time.Hour,
	})
	return func(next http.Handler) http.Handler {
		admin := cors(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/v1/admin/") {
				admin.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// newEventRelay publishes the committed events of the outbox to NATS JetStream,
// each with the ID the outbox stamped as its message ID, which JetStream
// deduplicates on.
func newEventRelay(c *ioc.Container) *outbox.Relay {
	cfg, box := c.Need[Config](), c.Need[*outbox.Outbox]()
	pub := dovenats.NewStreamPublisher(c.Need[jetstream.JetStream](), eventStream(cfg.Events))
	return box.Relay(pub, outbox.RelayConfig{
		Interval: cfg.Events.Interval, Concurrency: cfg.Events.Concurrency, Retention: cfg.Events.Retention,
		Retry:   c.Need[*otelresil.Metrics]().Retry("events", resil.Retry{Delay: 100 * time.Millisecond, MaxDelay: 30 * time.Second}),
		Claimer: box.Claimer(), Logger: c.Need[baseLogger]().Logger,
	})
}

// eventStream is the stream of the events, over every subject under the prefix,
// kept for MaxAge. It describes the one that crate creates: an existing stream
// is left as its owner configured it.
func eventStream(cfg Events) jetstream.StreamConfig {
	return jetstream.StreamConfig{
		Name: cfg.Stream, Description: "crate's events: files completed and deleted",
		Subjects: []string{cfg.SubjectPrefix + ".>"}, MaxAge: cfg.MaxAge, Storage: jetstream.FileStorage, Duplicates: 2 * time.Minute,
	}
}

// newDispatcher posts the queued webhooks to the apps' endpoints.
func newDispatcher(c *ioc.Container) (*hail.Dispatcher, error) {
	cfg, ins := c.Need[Config](), c.Need[*telemetry.Instruments]()
	sender := &hail.Sender{UserAgent: "crate", Client: c.Need[*endpoints.Endpoints]().Client()}
	return hail.NewDispatcher(c.Need[*hail.Queue](), hail.ResolverFunc(c.Need[*live.Settings]().Endpoint), hail.DispatcherConfig{
		Lifetime: cfg.Webhooks.Lifetime, Timeout: cfg.Webhooks.Timeout, Logger: c.Need[*slog.Logger](), Send: sender.Send,
		Middleware: []hail.Middleware{otelhail.Middleware(ins)}, Extract: otelhail.Extract(ins), OnOutcome: otelhail.OnOutcome(ins, nil),
	})
}
