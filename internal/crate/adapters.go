package crate

import (
	"context"
	"fmt"
	"github.com/luminyra/obs/oteldove"
	"go.opentelemetry.io/otel/metric"
	"log/slog"
	"net/http"
	"strings"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/postgres"
	"github.com/luminyra/crate/event"
	"github.com/luminyra/crate/internal/adapter/imgproxy"
	"github.com/luminyra/crate/internal/adapter/meter"
	"github.com/luminyra/crate/internal/adapter/outbound"
	"github.com/luminyra/crate/internal/adapter/persistence"
	"github.com/luminyra/crate/internal/adapter/storage"
	"github.com/luminyra/crate/internal/application/console"
	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/disc"
	discovery "github.com/luminyra/disc/consul"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/hail"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/otelcask"
	"github.com/luminyra/obs/otelhail"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/obs/oteltrans"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/srv"
	"github.com/luminyra/wake"
	wardsdk "github.com/luminyra/ward/sdk"
	"github.com/luminyra/writ"
	"github.com/luminyra/writ/otelwrit"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// natsConn is the NATS connection, which the container closes, with the
// gauge that records whether it is up.
type natsConn struct {
	*natsgo.Conn
	gauge metric.Registration
}

func (c natsConn) Close() error {
	err := c.gauge.Unregister()
	c.Conn.Close()
	return err
}

// wardClient calls the instances of ward that discovery reports. The container
// closes it.
type wardClient struct{ *oteltrans.HTTPClient }

func (c wardClient) Close() error { c.HTTPClient.Close(); return nil }

func registerAdapters(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*telemetry.Instruments, error) {
		cfg, o := c.Need[Config](), c.Need[Options]()
		tc := cfg.Telemetry
		tc.Prometheus = tc.Prometheus || !cfg.Internal.Disabled
		ins, err := telemetry.Setup(context.Background(), tc, telemetry.WithService("crate", o.Version), telemetry.WithErrorLogger(c.Need[baseLogger]().Logger))
		if err != nil {
			return nil, fmt.Errorf("telemetry: %w", err)
		}
		return ins, nil
	})
	c.Provide(func(c *ioc.Container) (*otelresil.Metrics, error) {
		return otelresil.New(c.Need[*telemetry.Instruments]()), nil
	})
	c.Provide(func(c *ioc.Container) (*meter.Metrics, error) {
		return meter.New(c.Need[*telemetry.Instruments]().MeterProvider())
	})
	c.Provide(func(c *ioc.Container) (*cask.DB, error) {
		db, err := cask.Open(postgres.Driver, c.Need[Config]().Database, cask.Config{Dialect: cask.Postgres, Hook: otelcask.Hook(c.Need[*telemetry.Instruments]())})
		if err != nil {
			return nil, fmt.Errorf("database: %w", err)
		}
		return db, nil
	})
	c.Provide(func(c *ioc.Container) (*outbox.Outbox, error) {
		return outbox.New(c.Need[*cask.DB]().Pool(), outbox.Config{Table: "crate_events", Dialect: outbox.Postgres})
	})
	c.Provide(func(c *ioc.Container) (*hail.Queue, error) {
		db := c.Need[*cask.DB]()
		return hail.NewQueue(db.Pool(), hail.QueueConfig{Table: "crate_webhooks", TxOf: db.TxOf, Inject: otelhail.Inject(c.Need[*telemetry.Instruments]())})
	})
	c.Provide(func(c *ioc.Container) (*storage.Storage, error) {
		cfg := c.Need[Config]()
		sc := cfg.Storage.Config
		// No client timeout: each request has a deadline of its own.
		base := http.DefaultTransport.(*http.Transport).Clone()
		base.MaxIdleConnsPerHost = 16
		sc.Client = &http.Client{Transport: c.Need[*telemetry.Instruments]().HTTPTransport(base, telemetry.WithRedactedPath())}
		s, err := storage.New(storage.Config{
			Config: sc, PublicEndpoint: cfg.Storage.PublicEndpoint, Timeout: cfg.Storage.Timeout,
			Lifetime: cfg.Download.Lifetime, Window: cfg.Download.Window,
		})
		if err != nil {
			return nil, srv.UsageError(fmt.Errorf("storage: %w", err))
		}
		return s, nil
	})
	c.Provide(func(c *ioc.Container) (membership, error) {
		cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
		d, a, err := discovery.Join(cfg.Discovery, "crate", nil, logger)
		if err != nil {
			return membership{}, srv.UsageError(fmt.Errorf("discovery: %w", err))
		}
		id, err := workload.New(cfg.Identity, "crate", logger)
		if err != nil {
			return membership{}, srv.UsageError(fmt.Errorf("identity: %w", err))
		}
		return membership{discoverer: d, announcer: a, identity: id}, nil
	})
	c.Provide(func(c *ioc.Container) (wardClient, error) {
		m := c.Need[membership]()
		client, err := oteltrans.NewHTTPClient(c.Need[*telemetry.Instruments](), oteltrans.HTTPConfig{
			Name: "ward", Target: wardHTTP, Discoverer: m.discoverer, Identity: m.identity, Metrics: c.Need[*otelresil.Metrics](),
		})
		if err != nil {
			return wardClient{}, srv.UsageError(fmt.Errorf("auth.jwks_url: %w", err))
		}
		return wardClient{client}, nil
	})
	c.Provide(func(c *ioc.Container) (*wardsdk.Verifier, error) {
		cfg := c.Need[Config]()
		return newVerifier(c, cfg.AppIDs(), cfg.Auth.GatewaySecrets)
	})
	c.Provide(func(c *ioc.Container) (consoleVerifier, error) {
		// Without gateway secrets: a gateway's signed headers make no operator.
		v, err := newVerifier(c, []string{c.Need[Config]().Console.App}, nil)
		return consoleVerifier{v}, err
	})
	c.Provide(func(c *ioc.Container) (*wake.Recorder, error) {
		store, err := wake.NewSQL(c.Need[*cask.DB](), wake.SQLConfig{Table: "crate_audit"})
		if err != nil {
			return nil, fmt.Errorf("audit: %w", err)
		}
		return wake.New(store, wake.Options{})
	})
	c.Provide(func(c *ioc.Container) (natsConn, error) {
		// NATS may come later, and go: the outbox keeps crate's events, the
		// stream keeps ward's, and all else goes on without it. So it is a
		// metric and lines in the log, not a condition of being ready, which
		// would take crate out of discovery over it.
		nc, err := dovenats.Connect(c.Need[Config]().NATS, dovenats.ConnectOptions{Name: "crate", Logger: c.Need[*slog.Logger](), Retry: true})
		if err != nil {
			return natsConn{}, fmt.Errorf("nats: %w", err)
		}
		gauge, err := oteldove.ObserveConnection(c.Need[*telemetry.Instruments](), "nats", nc)
		if err != nil {
			nc.Close()
			return natsConn{}, fmt.Errorf("nats: %w", err)
		}
		return natsConn{Conn: nc, gauge: gauge}, nil
	})
	c.Provide(func(c *ioc.Container) (jetstream.JetStream, error) {
		js, err := jetstream.New(c.Need[natsConn]().Conn)
		if err != nil {
			return nil, fmt.Errorf("nats: %w", err)
		}
		return js, nil
	})
	c.Provide(newFiles)
	c.Provide(func(c *ioc.Container) (*console.Service, error) {
		cfg := c.Need[Config]()
		return &console.Service{
			Store: persistence.New(c.Need[*cask.DB]()), Apps: cfg.consoleApps(), Audit: c.Need[*wake.Recorder](), KeepAudit: cfg.Console.AuditRetention,
			Layers: layers(c),
		}, nil
	})
}

// consoleVerifier checks the access tokens of the console's app.
type consoleVerifier struct{ *wardsdk.Verifier }

// newVerifier checks ward's access tokens of apps and, with secrets, the
// identity headers that a gateway signed.
func newVerifier(c *ioc.Container, apps, secrets []string) (*wardsdk.Verifier, error) {
	cfg := c.Need[Config]()
	jwks, url := cfg.Auth.JWKS, cfg.Auth.JWKSURL
	if path, ok := strings.CutPrefix(url, wardHTTP); ok {
		client := c.Need[wardClient]()
		jwks.Client, url = client.Client, client.Origin+path
		// Without an identity, ward is called in the clear on the private
		// network that Consul describes.
		jwks.AllowHTTP = true
	} else if id := c.Need[membership]().identity; id != nil {
		// ward's keys come from ward itself, over mutual TLS.
		jwks.Client = id.HTTPClient("ward")
	}
	v, err := wardsdk.NewVerifier(wardsdk.VerifierConfig{
		Issuer: cfg.Auth.Issuer, Apps: apps, JWKSURL: url, JWKS: jwks, Leeway: cfg.Auth.Leeway, GatewaySecrets: secrets,
	})
	if err != nil {
		return nil, srv.UsageError(fmt.Errorf("auth: %w", err))
	}
	return v, nil
}

// layers are the outermost layers of every use case.
func layers(c *ioc.Container) []writ.Layer {
	return []writ.Layer{otelwrit.Middleware(c.Need[*telemetry.Instruments]()), writ.Log(c.Need[*slog.Logger](), writ.RefusedWhen(file.Refusal))}
}

// newFiles assembles the use cases.
func newFiles(c *ioc.Container) (*files.Service, error) {
	cfg, db, logger := c.Need[Config](), c.Need[*cask.DB](), c.Need[*slog.Logger]()
	endpoints := cfg.endpoints()
	events := &outbound.Events{
		Prefix: cfg.Events.SubjectPrefix, Queue: c.Need[*hail.Queue](),
		Accepts: func(app string, t event.Type) bool {
			ep, ok := endpoints[app]
			return ok && ep.Accepts(string(t))
		},
	}
	var box *outbox.Outbox
	if cfg.Events.Enabled {
		box = c.Need[*outbox.Outbox]()
	}
	s := &files.Service{
		Store: persistence.New(db), Storage: c.Need[*storage.Storage](), Meter: c.Need[*meter.Metrics](), Apps: cfg.apps(),
		Rules:      file.Rules{SingleUpTo: cfg.Upload.SingleUpTo, PartSize: cfg.Upload.PartSize, CompleteWithin: cfg.Upload.CompleteWithin},
		AddressTTL: cfg.Upload.TTL,
		Layers:     layers(c),
		Commit:     events.Commit(db, box),
		Audit:      c.Need[*wake.Recorder](),
		Logger:     logger,
	}
	if cfg.Imgproxy.Enabled() {
		signer, err := imgproxy.New(cfg.Imgproxy, cfg.Storage.Bucket, cfg.variants())
		if err != nil {
			return nil, srv.UsageError(fmt.Errorf("imgproxy: %w", err))
		}
		s.Variants = signer
	}
	return s, nil
}

// membership is crate's place among the services: the discoverer of the
// disc:/// addresses it calls, and the announcer of its own, each nil without
// discovery, and its identity, nil without one.
type membership struct {
	discoverer disc.Discoverer
	announcer  *disc.Announcer
	identity   *workload.Identity
}
