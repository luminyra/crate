package crate

import (
	"cmp"
	"maps"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/crate/event"
	"github.com/luminyra/crate/internal/adapter/imgproxy"
	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/crate/internal/port/rpc"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/hail"
	"github.com/luminyra/seal/box"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/veto"
)

const (
	// minKeyLength is the shortest backend key: crate_sk_ and 26 more
	// characters, as crate key makes them.
	minKeyLength = len(rpc.KeyPrefix) + 26
	// maxName is the longest name of an app, a purpose or a variant.
	maxName = 64
	// maxAddressTTL is the longest that an address may work: S3 signs none for
	// longer.
	maxAddressTTL = 7 * 24 * time.Hour
	// defaultOpenConns is how many connections cask opens unless told.
	defaultOpenConns = 20
)

func at(list string, i int) string { return list + "[" + strconv.Itoa(i) + "]" }

func address(p *veto.Collector, field, addr string) {
	if _, _, err := net.SplitHostPort(addr); err != nil {
		p.Addf(field, "must be host:port")
	}
}

func webhookSecrets(p *veto.Collector, field string, secrets []string) {
	for i, s := range secrets {
		if _, err := hail.ParseSecret(s); err != nil {
			p.Addf(at(field, i), "must be a webhook secret (whsec_..., at least 16 bytes)")
		}
	}
}

func httpURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

// validName reports whether s names an app, a purpose or a variant.
func validName(s string) bool { return len(s) <= maxName && file.Plain(s) }

// Validate reports every invalid setting at once, as a *veto.Error. conf calls
// it, and the Validate methods of the sections that have one, such as storage
// and imgproxy. The other sections check themselves in methods called here, and
// the rest relates one to another.
func (c *Config) Validate() error {
	var p veto.Collector
	c.validateApps(&p)
	p.Check("auth", c.Auth.validate(c.Discovery.Enabled))
	p.Check("ward", c.Ward.validate())
	p.Check("console", c.Console.validate())
	if c.Console.App != "" && slices.Contains(c.AppIDs(), c.Console.App) {
		// Otherwise its users' tokens would be operators' tokens.
		p.Addf("console.app", "must be an app of its own, not one of apps")
	}
	for app := range c.Ward.Webhook.AppSecrets {
		if !slices.Contains(c.AppIDs(), app) {
			p.Addf("ward.webhook.app_secrets."+app, "names no app in apps")
		}
	}
	if c.Ward.Webhook.Configured() && c.Internal.Disabled {
		p.Addf("ward.webhook", "is served on the internal listener, which is disabled")
	}
	if open := cmp.Or(c.Database.MaxOpenConns, defaultOpenConns); c.Events.Enabled && open > 0 && open <= c.Events.Concurrency {
		p.Addf("database.max_open_conns", "must be above events.concurrency")
	}
	p.Check("storage", c.Storage.validate())
	p.Check("upload", c.Upload.validate())
	p.Check("download", c.Download.validate())
	if c.CleanUp.Interval <= 0 || c.CleanUp.Batch < 1 {
		p.Addf("clean_up", "interval and batch must be positive")
	}
	if c.Webhooks.Lifetime <= 0 || c.Webhooks.Timeout <= 0 {
		p.Addf("webhooks", "lifetime and timeout must be positive")
	}
	p.Check("events", c.Events.validate())
	if c.Events.Enabled || c.Ward.Events.Enabled {
		p.Check("", veto.Field("nats.url", c.NATS.URL, veto.Required, dovenats.CheckURL))
	}
	address(&p, "http.addr", c.HTTP.Addr)
	address(&p, "grpc.addr", c.GRPC.Addr)
	if !c.Internal.Disabled {
		address(&p, "internal.addr", c.Internal.Addr)
	}
	return p.Err()
}

// validateApps checks the apps, whose IDs and keys must differ.
func (c *Config) validateApps(p *veto.Collector) {
	if len(c.Apps) == 0 {
		p.Addf("apps", "must list at least one app")
	}
	seen, keys := map[string]bool{}, map[string]bool{}
	for i, a := range c.Apps {
		field := at("apps", i)
		p.Check(field, a.validate(c.Imgproxy.Enabled()))
		if seen[a.ID] {
			p.Addf(field+".id", "is listed twice")
		}
		seen[a.ID] = true
		for j, k := range a.Keys {
			if keys[k] {
				p.Addf(at(field+".keys", j), "is used twice")
			}
			keys[k] = true
		}
	}
}

func (a App) validate(imgproxy bool) error {
	var p veto.Collector
	if !validName(a.ID) {
		p.Addf("id", "must be an app ID of up to 64 letters, digits and ._-")
	}
	if len(a.Keys) == 0 {
		p.Addf("keys", "must list at least one key for the app's backends")
	}
	for i, k := range a.Keys {
		if !strings.HasPrefix(k, rpc.KeyPrefix) || len(k) < minKeyLength {
			p.Addf(at("keys", i), "must be a key that crate key made, starting with %s", rpc.KeyPrefix)
		}
	}
	if len(a.Purposes) == 0 {
		p.Addf("purposes", "must list at least one purpose")
	}
	seen, open := map[string]bool{}, false
	for i, x := range a.Purposes {
		field := at("purposes", i)
		p.Check(field, x.validate(imgproxy))
		if seen[x.Name] {
			p.Addf(field+".name", "is listed twice")
		}
		seen[x.Name] = true
		open = open || slices.Contains(x.Uploaders, "users") || slices.Contains(x.Uploaders, "machines")
	}
	if open && (a.Limits.DailyUploads < 1 || a.Limits.DailyBytes < 1) {
		p.Addf("limits", "daily_uploads and daily_bytes must be positive when users or machines upload")
	}
	if a.Webhook.Enabled {
		p.Check("webhook", a.Webhook.validate())
	}
	return p.Err()
}

func (x Purpose) validate(proxied bool) error {
	var p veto.Collector
	if !validName(x.Name) {
		p.Addf("name", "must be up to 64 letters, digits and ._-")
	}
	if len(x.Uploaders) == 0 {
		p.Addf("uploaders", "must list users, machines or both, or backend for neither")
	}
	for i, u := range x.Uploaders {
		if u != "users" && u != "machines" && u != "backend" {
			p.Addf(at("uploaders", i), "must be users, machines or backend")
		}
	}
	if x.Downloads != string(file.ToApp) && x.Downloads != string(file.ToBackend) {
		p.Addf("downloads", "must be app or backend")
	}
	if len(x.Types) == 0 {
		p.Addf("types", "must list at least one content type and its largest size")
	}
	images := false
	for _, t := range slices.Sorted(maps.Keys(x.Types)) {
		size, field := x.Types[t], "types."+strconv.Quote(t)
		switch {
		case !file.ValidType(t):
			p.Addf(field, "must be a content type in lower case and without parameters, such as image/png")
		case file.Scriptable(t):
			p.Addf(field, "is never taken: such files can run script in a browser")
		case size < 1 || size > file.MaxSize:
			p.Addf(field, "must be 1 byte to 5 TiB")
		}
		images = images || file.Image(t)
	}
	if x.Retention < 0 {
		p.Addf("retention", "must not be negative")
	}
	switch x.OnUploaderDeleted {
	case "", "delete", "keep":
	default:
		p.Addf("on_uploader_deleted", "must be delete or keep")
	}
	x.validateVariants(&p, proxied, images)
	return p.Err()
}

func (x Purpose) validateVariants(p *veto.Collector, proxied, images bool) {
	switch {
	case len(x.Variants) == 0:
		return
	case !proxied:
		p.Addf("variants", "need an imgproxy: set imgproxy.url, key and salt")
	case !images:
		p.Addf("variants", "need a type of images")
	}
	for _, name := range slices.Sorted(maps.Keys(x.Variants)) {
		if !validName(name) {
			p.Addf("variants."+strconv.Quote(name), "must be named with up to 64 letters, digits and ._-")
		}
		p.Check("variants."+name, imgproxy.Variant.Validate(x.Variants[name]))
	}
	if len(x.Variants) > files.MaxVariants {
		p.Addf("variants", "must be at most %d", files.MaxVariants)
	}
}

func (w AppWebhook) validate() error {
	var p veto.Collector
	if !httpURL(w.URL) {
		p.Addf("url", "must be an http or https URL")
	}
	if len(w.Secrets) == 0 {
		p.Addf("secrets", "must list a webhook secret (whsec_...)")
	}
	webhookSecrets(&p, "secrets", w.Secrets)
	for i, e := range w.Events {
		if !slices.ContainsFunc(event.Types, func(t event.Type) bool { return t.Matches(e) }) {
			p.Addf(at("events", i), "names no event type of crate")
		}
	}
	return p.Err()
}

// wardHTTP is the discovery name of ward's HTTP listener in a jwks_url.
const wardHTTP = "disc:///ward-http"

func (a Auth) validate(discovered bool) error {
	var p veto.Collector
	if !httpURL(a.Issuer) {
		p.Addf("issuer", "must be ward's public URL, such as https://auth.example.com")
	}
	if strings.HasPrefix(a.JWKSURL, "disc:") {
		switch {
		case !strings.HasPrefix(a.JWKSURL, wardHTTP+"/"):
			p.Addf("jwks_url", "must be %s/.well-known/jwks.json to find ward by discovery", wardHTTP)
		case !discovered:
			p.Addf("jwks_url", "disc:/// needs discovery.enabled")
		}
	} else {
		a.validateKeys(&p)
	}
	if a.Leeway < 0 {
		p.Addf("leeway", "must not be negative")
	}
	for i, s := range a.GatewaySecrets {
		if b, err := box.DecodeBase64(s); err != nil || len(b) < pass.MinSecretSize {
			p.Addf(at("gateway_secrets", i), "must be base64 of at least %d bytes", pass.MinSecretSize)
		}
	}
	return p.Err()
}

// validateKeys checks the URL that ward's keys are read from: the issuer unless
// jwks_url says otherwise.
func (a Auth) validateKeys(p *veto.Collector) {
	field, keys := "issuer", a.Issuer
	if a.JWKSURL != "" {
		field, keys = "jwks_url", a.JWKSURL
		if !httpURL(keys) {
			p.Addf(field, "must be an http or https URL")
		}
	}
	if u, err := url.Parse(keys); err == nil && u.Scheme == "http" && !a.JWKS.AllowHTTP && !veto.Loopback(u.Hostname()) {
		p.Addf(field, "must be https to read ward's keys, or set auth.jwks.allow_http")
	}
}

func (w Ward) validate() error {
	var p veto.Collector
	if w.Events.Enabled {
		stream(&p, "events.", w.Events.SubjectPrefix, w.Events.Stream)
		if !validToken(w.Events.Group) {
			p.Addf("events.group", "must be a consumer name without '.', '*', '>' or spaces")
		}
	}
	if !strings.HasPrefix(w.Webhook.Path, "/") || strings.ContainsAny(w.Webhook.Path, " {}") {
		p.Addf("webhook.path", "must be a path that starts with /")
	}
	webhookSecrets(&p, "webhook.secrets", w.Webhook.Secrets)
	for app, secrets := range w.Webhook.AppSecrets {
		webhookSecrets(&p, "webhook.app_secrets."+app, secrets)
	}
	for app, key := range w.SecretKeys {
		if !strings.HasPrefix(key, "sk_") {
			p.Addf("secret_keys."+app, "must be a secret key that ward issued, starting with sk_")
		}
	}
	return p.Err()
}

func (k Console) validate() error {
	var p veto.Collector
	if k.AuditRetention < 0 {
		p.Addf("audit_retention", "must not be negative")
	}
	if k.App == "" {
		if len(k.CORSOrigins) > 0 {
			p.Addf("app", "must name the console's ward app for cors_origins to mean anything")
		}
		return p.Err()
	}
	if !validName(k.App) {
		p.Addf("app", "must be an app ID of up to 64 letters, digits and ._-")
	}
	for field, roles := range map[string][]string{"admin_roles": k.AdminRoles, "viewer_roles": k.ViewerRoles} {
		for i, r := range roles {
			if strings.TrimSpace(r) == "" {
				p.Addf(at(field, i), "must name a role")
			}
		}
	}
	if len(k.AdminRoles)+len(k.ViewerRoles) == 0 {
		p.Addf("admin_roles", "must name a role, or no one could sign in")
	}
	for i, o := range k.CORSOrigins {
		u, err := url.Parse(o)
		if err != nil || !httpURL(o) || strings.Contains(u.Host, "*") || u.Scheme+"://"+u.Host != o || strings.ToLower(o) != o {
			p.Addf(at("cors_origins", i), "must be an origin such as https://console.example.com, without a path or wildcard")
		}
	}
	return p.Err()
}

// validate checks what silo's Config, whose Validate conf calls, does not.
func (s Storage) validate() error {
	var p veto.Collector
	if s.PublicEndpoint != "" && !httpURL(s.PublicEndpoint) {
		p.Addf("public_endpoint", "must be an http or https URL")
	}
	if s.Timeout <= 0 {
		p.Addf("timeout", "must be positive")
	}
	return p.Err()
}

func (u Upload) validate() error {
	var p veto.Collector
	if u.TTL < time.Minute || u.TTL > 12*time.Hour {
		p.Addf("ttl", "must be 1m to 12h")
	}
	if u.SingleUpTo < 1 || u.SingleUpTo > file.MaxPartSize {
		p.Addf("single_up_to", "must be 1 byte to 5 GiB")
	}
	if u.PartSize < file.MinPartSize || u.PartSize > file.MaxPartSize {
		p.Addf("part_size", "must be 5 MiB to 5 GiB")
	}
	if u.CompleteWithin < u.TTL || u.CompleteWithin > maxAddressTTL {
		p.Addf("complete_within", "must be ttl to 168h")
	}
	return p.Err()
}

func (d Download) validate() error {
	var p veto.Collector
	if d.Lifetime < time.Minute {
		p.Addf("lifetime", "must be at least 1m")
	}
	if d.Window < time.Second {
		p.Addf("window", "must be at least 1s")
	}
	if d.Lifetime+d.Window > maxAddressTTL {
		p.Addf("", "lifetime and window must be at most 168h together")
	}
	return p.Err()
}

func (e Events) validate() error {
	var p veto.Collector
	if !e.Enabled {
		return nil
	}
	stream(&p, "", e.SubjectPrefix, e.Stream)
	if e.MaxAge <= 0 || e.Interval <= 0 || e.Concurrency < 1 || e.Retention <= 0 {
		p.Addf("", "max_age, interval, concurrency and retention must be positive")
	}
	return p.Err()
}

func stream(p *veto.Collector, section, prefix, name string) {
	for t := range strings.SplitSeq(prefix, ".") {
		if !validToken(t) {
			p.Addf(section+"subject_prefix", "must be a NATS subject without wildcards")
			break
		}
	}
	if !validToken(name) {
		p.Addf(section+"stream", "must be a stream name without '.', '*', '>' or spaces")
	}
}

// validToken reports whether s is a non-empty NATS subject token.
func validToken(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool {
		return r <= ' ' || r == '.' || r == '*' || r == '>' || r > 0x7e
	})
}
