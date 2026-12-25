// Package crate assembles and runs the crate process: its configuration, its
// adapters and the servers, relays and jobs that srv runs.
package crate

import (
	"errors"
	"flag"
	"io"
	"net/netip"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf"
	"github.com/luminyra/conf/consul"
	"github.com/luminyra/crate/internal/adapter/imgproxy"
	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/domain/file"
	discovery "github.com/luminyra/disc/consul"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/hail"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/silo"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
)

// Config is the whole configuration. crate reads it at start, and again when
// it changes: the secrets of ward.webhook take effect at once, and a change of
// anything else is logged and waits for the next start.
type Config struct {
	// Apps are the ward apps crate serves, each with its keys, purposes and
	// limits.
	Apps     []App           `toml:"apps" reload:"restart"`
	Auth     Auth            `toml:"auth" env:"AUTH" reload:"restart"`
	Ward     Ward            `toml:"ward" env:"WARD"`
	Database cask.PoolConfig `toml:"database" env:"DATABASE" reload:"restart"`
	// Storage is the bucket of the files.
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

// App is a ward app that crate serves.
type App struct {
	// ID is the app's ID, the aud of its access tokens. It is part of the
	// path of the app's files in the bucket.
	ID string `toml:"id"`
	// Name is what the console calls the app. Empty is its ID.
	Name string `toml:"name"`
	// Keys are the crate_sk_ keys its backends call crate with. List the old
	// and the new one while a key rotates; crate key makes one.
	Keys []string `toml:"keys" secret:"true"`
	// Purposes are what the app takes files for.
	Purposes []Purpose `toml:"purposes"`
	// Limits bound what each user and machine uploads.
	Limits Limits `toml:"limits"`
	// Webhook is where the app's events are posted. Not enabled, they are not.
	Webhook AppWebhook `toml:"webhook"`
}

// Purpose is something an app takes files for, such as avatar.
type Purpose struct {
	// Name is what uploads name it by.
	Name string `toml:"name"`
	// Uploaders are who may upload: users, machines, or backend for nobody
	// else. The app's backend always may.
	Uploaders []string `toml:"uploaders"`
	// Downloads is app, when every signed-in caller of the app who holds a
	// file's key may read it, or backend, when only the backend gets its
	// address and gives it to whom it likes. The uploader always may read it.
	Downloads string `toml:"downloads"`
	// Types are the content types taken, with the largest size of each in
	// bytes.
	Types map[string]int64 `toml:"types"`
	// Retention, when set, is how long after its completion a file is
	// deleted. It applies to files completed from then on.
	Retention time.Duration `toml:"retention"`
	// OnUploaderDeleted is delete, the default, or keep: what becomes of the
	// files of a user or machine that ward deleted.
	OnUploaderDeleted string `toml:"on_uploader_deleted"`
	// Variants are those of its images that clients may ask for, by name.
	Variants map[string]imgproxy.Variant `toml:"variants"`
}

// Limits are what each user and machine of an app may upload in a day, which
// starts at midnight UTC. An upload counts when it is allowed, completed or
// not. Backends have no limits.
type Limits struct {
	DailyUploads int64 `toml:"daily_uploads"`
	DailyBytes   int64 `toml:"daily_bytes"`
}

// AppWebhook is an app's webhook endpoint.
type AppWebhook struct {
	// Enabled sends to the endpoint. One not enabled gets nothing, and its
	// other settings are not checked.
	Enabled bool   `toml:"enabled"`
	URL     string `toml:"url"`
	// Secrets sign each request, as Standard Webhooks describes: whsec_
	// secrets, each of which the endpoint may verify with.
	Secrets []string `toml:"secrets" secret:"true"`
	// Events are the event types the endpoint takes, exact or a prefix ending
	// in *. Empty is every type.
	Events []string `toml:"events"`
}

// endpoint returns the hail endpoint of w.
func (w AppWebhook) endpoint() hail.Endpoint {
	ep := hail.Endpoint{URL: w.URL, Types: w.Events}
	if len(ep.Types) == 0 {
		ep.Types = []string{"*"}
	}
	for _, s := range w.Secrets {
		if secret, err := hail.ParseSecret(s); err == nil {
			ep.Secrets = append(ep.Secrets, secret)
		}
	}
	return ep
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
	// SecretKeys are the apps' sk_ secret keys at ward, by app ID, with which
	// "crate user delete" asks who was deleted. The crate that serves does not
	// use them.
	SecretKeys map[string]string `toml:"secret_keys" secret:"true"`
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

// Storage is a bucket of an S3-compatible service.
type Storage struct {
	silo.Config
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
	// knows of files, open them and delete them, and ViewerRoles those that
	// only let them see it.
	AdminRoles  []string `toml:"admin_roles" env:"ADMIN_ROLES" default:"crate.admin"`
	ViewerRoles []string `toml:"viewer_roles" env:"VIEWER_ROLES" default:"crate.viewer"`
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
	// AllowPrivateNetworks lets the apps' webhook URLs reach private, loopback
	// and link-local addresses, for apps on crate's own network. Off, such
	// addresses are refused against server-side request forgery.
	AllowPrivateNetworks bool `toml:"allow_private_networks" env:"ALLOW_PRIVATE_NETWORKS"`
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

// AppIDs returns the IDs of the apps.
func (c *Config) AppIDs() []string {
	ids := make([]string, len(c.Apps))
	for i, a := range c.Apps {
		ids[i] = a.ID
	}
	return ids
}

// keys returns the backend keys of each app.
func (c *Config) keys() map[string][]string {
	out := map[string][]string{}
	for _, a := range c.Apps {
		out[a.ID] = a.Keys
	}
	return out
}

// endpoints returns the enabled webhook endpoints of the apps by app ID.
func (c *Config) endpoints() map[string]hail.Endpoint {
	out := map[string]hail.Endpoint{}
	for _, a := range c.Apps {
		if a.Webhook.Enabled {
			out[a.ID] = a.Webhook.endpoint()
		}
	}
	return out
}

// hears reports whether crate learns of the users and machines that ward
// deleted.
func (c *Config) hears() bool { return c.Ward.Events.Enabled || c.Ward.Webhook.Configured() }

// apps returns what the use cases know of each app.
func (c *Config) apps() map[string]files.App {
	out := map[string]files.App{}
	for _, a := range c.Apps {
		app := files.App{Purposes: map[string]file.Purpose{}, Limits: file.Limits{Uploads: a.Limits.DailyUploads, Bytes: a.Limits.DailyBytes}}
		for _, p := range a.Purposes {
			app.Purposes[p.Name] = p.domain()
		}
		out[a.ID] = app
	}
	return out
}

func (x Purpose) domain() file.Purpose {
	out := file.Purpose{
		Name: x.Name, Uploaders: file.Uploaders{Users: slices.Contains(x.Uploaders, "users"), Machines: slices.Contains(x.Uploaders, "machines")},
		Downloads: file.Access(x.Downloads), Types: x.Types, Retention: x.Retention, KeepDeleted: x.OnUploaderDeleted == "keep",
	}
	for name := range x.Variants {
		out.Variants = append(out.Variants, name)
	}
	return out
}

// variants returns the variants of every purpose.
func (c *Config) variants() map[imgproxy.Name]imgproxy.Variant {
	out := map[imgproxy.Name]imgproxy.Variant{}
	for _, a := range c.Apps {
		for _, p := range a.Purposes {
			for name, v := range p.Variants {
				out[imgproxy.Name{App: a.ID, Purpose: p.Name, Variant: name}] = v
			}
		}
	}
	return out
}
