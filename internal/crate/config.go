// Package crate assembles and runs the crate process: its configuration, its
// adapters and the servers, relays and jobs that srv runs.
package crate

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"os"
	"syscall"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf"
	"github.com/luminyra/conf/consul"
	"github.com/luminyra/crate/internal/adapter/imgproxy"
	discovery "github.com/luminyra/disc/consul"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/silo"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
)

// Config is what crate needs to start. The apps, their keys, purposes, limits and
// webhooks are in the database, where operators change them. crate reads it at
// start, and again when it changes: the secrets of ward.webhook take effect at
// once, and a change of anything else is logged and waits for the next start.
type Config struct {
	// Secrets are the keys that seal what crate keeps of others' secrets.
	Secrets  safe.Config     `toml:"secrets" env:"SECRETS" reload:"restart"`
	Auth     Auth            `toml:"auth" env:"AUTH" reload:"restart"`
	Ward     Ward            `toml:"ward" env:"WARD"`
	Database cask.PoolConfig `toml:"database" env:"DATABASE" reload:"restart"`
	// Storage is where the files are.
	Storage  Storage  `toml:"storage" env:"STORAGE" reload:"restart"`
	Upload   Upload   `toml:"upload" env:"UPLOAD" reload:"restart"`
	Download Download `toml:"download" env:"DOWNLOAD" reload:"restart"`
	// Imgproxy makes the variants of images. Without a url there are none.
	Imgproxy imgproxy.Config `toml:"imgproxy" env:"IMGPROXY" reload:"restart"`
	// Console serves the API of a web console to those who operate crate.
	Console  Console  `toml:"console" env:"CONSOLE" reload:"restart"`
	CleanUp  CleanUp  `toml:"clean_up" env:"CLEAN_UP" reload:"restart"`
	Webhooks Webhooks `toml:"webhooks" env:"WEBHOOKS" reload:"restart"`
	Events   Events   `toml:"events" env:"EVENTS" reload:"restart"`
	// NATS carries crate's events, with events.enabled, and ward's, with
	// ward.events.enabled.
	NATS      dovenats.Connection `toml:"nats" env:"NATS" reload:"restart"`
	HTTP      HTTP                `toml:"http" env:"HTTP" reload:"restart"`
	GRPC      GRPC                `toml:"grpc" env:"GRPC" reload:"restart"`
	Internal  Internal            `toml:"internal" env:"INTERNAL" reload:"restart"`
	Log       sl.Config           `toml:"log" env:"LOG" reload:"restart"`
	Telemetry telemetry.Config    `toml:"telemetry" env:"TELEMETRY" reload:"restart"`
	Lifecycle srv.Config          `toml:"lifecycle" env:"LIFECYCLE" reload:"restart"`
	// Discovery registers crate's gRPC address in Consul while it is ready, and
	// resolves a disc:/// auth.jwks_url.
	Discovery discovery.ServiceConfig `toml:"discovery" env:"DISCOVERY" reload:"restart"`
	// Identity is crate's identity among the platform's services: both
	// listeners serve mutual TLS with it, and crate reads ward's keys with it.
	Identity workload.Config `toml:"identity" env:"IDENTITY" reload:"restart"`
}

// Scheme starts crate's sealed values: "cenc1:<key ID>:<base64url>", the text
// form of seal/safe under crate's own label.
const Scheme = "cenc1"

// keyring returns the keys that seal the secrets of webhooks and the apps' ward
// keys in the database: the current one seals, and it and the previous ones
// open.
func (c *Config) keyring() (*safe.Keyring, error) {
	ring, err := c.Secrets.Keyring()
	if err != nil {
		return nil, fmt.Errorf("secrets.%w", err)
	}
	return ring.WithScheme(Scheme), nil
}

// Auth says how users and machines are authenticated: by ward's access tokens,
// and by the Identity-* headers that quay signs.
type Auth struct {
	// Issuer is ward's issuer setting. ward's keys are read from
	// <issuer>/.well-known/jwks.json, unless JWKSURL says otherwise.
	Issuer string `toml:"issuer" env:"ISSUER" required:"true"`
	// JWKSURL is where ward's keys are read instead: a URL, or with
	// discovery.enabled disc:///ward-http/.well-known/jwks.json, the instances
	// of ward that Consul reports.
	JWKSURL string          `toml:"jwks_url" env:"JWKS_URL"`
	JWKS    seal.JWKSConfig `toml:"jwks" env:"JWKS"`
	Leeway  time.Duration   `toml:"leeway" env:"LEEWAY" default:"30s"`
	// GatewaySecrets are the secrets with which quay signs the Identity-*
	// headers, each base64 of at least 32 bytes.
	GatewaySecrets []string `toml:"gateway_secrets" env:"GATEWAY_SECRETS" secret:"true"`
}

// Ward is how crate hears of the users and machines that ward deleted.
type Ward struct {
	// Events are ward's events over NATS JetStream.
	Events WardEvents `toml:"events" env:"EVENTS" reload:"restart"`
	// Webhook receives ward's webhooks on the internal listener.
	Webhook WardWebhook `toml:"webhook" env:"WEBHOOK"`
}

// WardEvents reads user.deleted and machine.deleted from the stream that ward
// publishes to, on the NATS that crate uses.
type WardEvents struct {
	Enabled bool `toml:"enabled" env:"ENABLED"`
	// Stream is ward's stream.
	Stream string `toml:"stream" env:"STREAM" default:"WARD_EVENTS"`
	// SubjectPrefix is ward's nats.subject_prefix.
	SubjectPrefix string `toml:"subject_prefix" env:"SUBJECT_PREFIX" default:"ward.events"`
	// Group names the durable consumers that crate's replicas share.
	Group string `toml:"group" env:"GROUP" default:"crate"`
}

// WardWebhook receives ward's webhooks, for deployments where ward does not
// publish to crate's NATS.
type WardWebhook struct {
	// Path is where ward posts, on the internal listener.
	Path string `toml:"path" env:"PATH" default:"/hooks/ward" reload:"restart"`
	// Secrets are the whsec_ secrets of webhooks that take the events of every
	// app crate serves. Secrets and AppSecrets reload at once.
	Secrets []string `toml:"secrets" env:"SECRETS" secret:"true"`
	// AppSecrets are the whsec_ secrets of each app's own webhooks, by app ID.
	AppSecrets map[string][]string `toml:"app_secrets" secret:"true"`
}

// Configured reports whether a secret is set, which turns the webhook on.
func (w WardWebhook) Configured() bool {
	if len(w.Secrets) > 0 {
		return true
	}
	for _, s := range w.AppSecrets {
		if len(s) > 0 {
			return true
		}
	}
	return false
}

// Storage is one or more buckets of an S3-compatible service. Its address and
// credentials are not for operators to change: with others, no file could be
// read, and the credentials may open more than crate's buckets.
type Storage struct {
	silo.Config
	// Buckets are more buckets that a purpose may use in place of bucket, with
	// the same credentials. Take none away that still has files.
	Buckets []string `toml:"buckets" env:"BUCKETS"`
	// PublicEndpoint is where clients reach the storage, when that is not
	// endpoint. The addresses are signed for it.
	PublicEndpoint string `toml:"public_endpoint" env:"PUBLIC_ENDPOINT"`
	// Timeout bounds each request that crate itself sends, but for the one
	// that assembles the parts of a large file.
	Timeout time.Duration `toml:"timeout" env:"TIMEOUT" default:"10s"`
}

// Upload says how files are uploaded.
type Upload struct {
	// TTL is how long the address of a part works.
	TTL time.Duration `toml:"ttl" env:"TTL" default:"15m"`
	// SingleUpTo is the largest file sent with one request, in bytes. A larger
	// one is sent in parts of PartSize, or of more when it would need over
	// 10,000 of them.
	SingleUpTo int64 `toml:"single_up_to" env:"SINGLE_UP_TO" default:"67108864"`
	PartSize   int64 `toml:"part_size" env:"PART_SIZE" default:"16777216"`
	// CompleteWithin is how long an upload may take. One not completed by then
	// is deleted, with its parts.
	CompleteWithin time.Duration `toml:"complete_within" env:"COMPLETE_WITHIN" default:"24h"`
}

// Download says how long the address of a file works.
type Download struct {
	// Lifetime is how long it works at least, and how long clients and CDNs
	// may keep the file.
	Lifetime time.Duration `toml:"lifetime" env:"LIFETIME" default:"1h"`
	// Window is how long a file keeps the same address.
	Window time.Duration `toml:"window" env:"WINDOW" default:"1h"`
}

// Console says who may use the operators' API, which a web console calls from
// the browser.
type Console struct {
	// App is the ward app that operators sign in to, whose access tokens
	// AdminService takes. Empty, crate does not serve AdminService.
	App string `toml:"app" env:"APP"`
	// AdminRoles are the roles in that app that let someone see what crate
	// knows of files, open them and delete them, SettingsRoles those that let
	// them change which apps crate serves and how, and make keys for their
	// backends, and ViewerRoles those that only let them see it all. Neither of
	// the first two includes the other.
	AdminRoles    []string `toml:"admin_roles" env:"ADMIN_ROLES" default:"crate.admin"`
	SettingsRoles []string `toml:"settings_roles" env:"SETTINGS_ROLES" default:"crate.settings"`
	ViewerRoles   []string `toml:"viewer_roles" env:"VIEWER_ROLES" default:"crate.viewer"`
	// CORSOrigins are the origins that the console is served from, such as
	// https://console.example.com. Pages of others cannot call AdminService.
	CORSOrigins []string `toml:"cors_origins" env:"CORS_ORIGINS"`
	// AuditRetention is how long the audit log keeps what operators did. Zero
	// keeps it for good.
	AuditRetention time.Duration `toml:"audit_retention" env:"AUDIT_RETENTION" default:"8760h"`
}

// CleanUp tunes the job that deletes what was abandoned or has expired, and
// removes deleted files from the storage.
type CleanUp struct {
	Interval time.Duration `toml:"interval" env:"INTERVAL" default:"30s"`
	Batch    int           `toml:"batch" env:"BATCH" default:"100"`
}

// Webhooks tunes the dispatcher of apps' webhooks.
type Webhooks struct {
	// Lifetime is how long a webhook that keeps failing is tried.
	Lifetime time.Duration `toml:"lifetime" env:"LIFETIME" default:"72h"`
	Timeout  time.Duration `toml:"timeout" env:"TIMEOUT" default:"10s"`
	// AllowNetworks are the internal networks that webhooks may be in, for apps
	// on crate's own network. crate refuses every other address that is not
	// public, since webhooks are set up while it runs: whoever may do that could
	// otherwise have crate call what only crate can reach.
	AllowNetworks []netip.Prefix `toml:"allow_networks" env:"ALLOW_NETWORKS"`
}

// Events publishes crate's events to NATS JetStream.
type Events struct {
	Enabled bool `toml:"enabled" env:"ENABLED"`
	// SubjectPrefix comes before the app and the type in each subject.
	SubjectPrefix string `toml:"subject_prefix" env:"SUBJECT_PREFIX" default:"crate.events"`
	// Stream is created over <subject_prefix>.> when it is missing.
	Stream      string        `toml:"stream" env:"STREAM" default:"CRATE_EVENTS"`
	MaxAge      time.Duration `toml:"max_age" env:"MAX_AGE" default:"168h"`
	Interval    time.Duration `toml:"interval" env:"INTERVAL" default:"500ms"`
	Concurrency int           `toml:"concurrency" env:"CONCURRENCY" default:"2"`
	Retention   time.Duration `toml:"retention" env:"RETENTION" default:"1h"`
}

// HTTP serves the HTTP/JSON API.
type HTTP struct {
	Addr           string         `toml:"addr" env:"ADDR" default:":8080"`
	TrustedProxies []netip.Prefix `toml:"trusted_proxies" env:"TRUSTED_PROXIES"`
}

// GRPC serves the gRPC API.
type GRPC struct {
	Addr string `toml:"addr" env:"ADDR" default:":9090"`
}

// Internal serves /metrics, /livez, /readyz and ward's webhooks, which clients
// must not reach.
type Internal struct {
	Addr     string `toml:"addr" env:"ADDR" default:":9100"`
	Disabled bool   `toml:"disabled" env:"DISABLED"`
}

// Decode decodes a TOML document strictly.
func Decode(data []byte, v any) error { return toml.Unmarshal(data, v) }

// Program returns how crate loads its configuration: from a Consul key when
// CRATE_CONSUL_KEY is set, then the file that -config or CRATE_CONFIG names,
// then CRATE_ variables; and the triggers that reload it besides SIGHUP.
func Program(lookup func(string) (string, bool)) (conf.Program, []conf.Trigger) {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	program := conf.Program{Name: "crate", Decode: Decode, Keys: "toml", Env: true, Lookup: lookup}
	key, ok := lookup("CRATE_CONSUL_KEY")
	if !ok || key == "" {
		return program, nil
	}
	kv := consul.KVConfig{Key: key}
	kv.Addr, _ = lookup("CRATE_CONSUL_ADDR")
	kv.Token, _ = lookup("CRATE_CONSUL_TOKEN")
	program.Sources = []conf.Source{consul.KV(kv, Decode)}
	return program, []conf.Trigger{consul.Changes(kv)}
}

// Load reads and validates the configuration once, for crate check.
func Load(args []string, lookup func(string) (string, bool), out io.Writer) (Config, error) {
	program, _ := Program(lookup)
	program.Output = out
	cfg, err := program.Load[Config](args)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		return cfg, srv.UsageError(err)
	}
	return cfg, err
}

// WatchConfig loads the configuration and watches it.
func WatchConfig(args []string, lookup func(string) (string, bool), out io.Writer) (*conf.Live[Config], error) {
	program, triggers := Program(lookup)
	program.Output = out
	live, err := program.Watch[Config](args, append(triggers, conf.Signal(syscall.SIGHUP))...)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		return nil, srv.UsageError(err)
	}
	return live, err
}

// buckets returns the buckets of the files, the default one first.
func (s Storage) buckets() []string { return append([]string{s.Bucket}, s.Buckets...) }

// hears reports whether crate learns of the users and machines that ward
// deleted.
func (c *Config) hears() bool { return c.Ward.Events.Enabled || c.Ward.Webhook.Configured() }
