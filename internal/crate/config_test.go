package crate

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/crate/internal/adapter/imgproxy"
	"github.com/luminyra/crate/internal/domain/file"
)

func lookup(env map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := env[k]; return v, ok }
}

const minimal = `
[[apps]]
id = "shop"
keys = ["crate_sk_ABCDEFGHIJKLMNOPQRSTUVWXYZ"]
limits = { daily_uploads = 10, daily_bytes = 1000 }
#app
[[apps.purposes]]
name = "avatar"
uploaders = ["users"]
downloads = "app"
types = { "image/png" = 100 }
#purpose

[auth]
issuer = "https://ward.test"
#auth

[database]
url = "postgres://crate@localhost/crate"

[storage]
endpoint = "https://s3.test"
bucket = "files"
access_key_id = "id"
secret_access_key = "secret"
#storage
`

const proxy = `
[imgproxy]
url = "https://img.test"
key = "00112233445566778899aabbccddeeff"
salt = "ffeeddccbbaa99887766554433221100"
`

const thumb = `variants = { thumb = { resize = "fill", width = 200, height = 200, format = "webp" } }`

// with puts settings in the place that mark names in minimal.
func with(mark, settings string) string {
	return strings.Replace(minimal, "#"+mark+"\n", settings+"\n", 1)
}

func load(t *testing.T, config string, env map[string]string) (Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "crate.toml")
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load([]string{"-config", path}, lookup(env), &bytes.Buffer{})
}

func TestLoad(t *testing.T) {
	cfg, err := load(t, with("purpose", thumb+"\nretention = \"720h\"\non_uploader_deleted = \"keep\"")+proxy, map[string]string{"CRATE_CLEAN_UP_BATCH": "7", "CRATE_STORAGE_PATH_STYLE": "true"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CleanUp.Batch != 7 || !cfg.Storage.PathStyle || cfg.Storage.Bucket != "files" || cfg.Upload.SingleUpTo != 64<<20 || cfg.Upload.PartSize != 16<<20 ||
		cfg.Upload.CompleteWithin != 24*time.Hour || cfg.Ward.Webhook.Path != "/hooks/ward" || cfg.Events.Enabled || cfg.hears() || cfg.HTTP.Addr != ":8080" {
		t.Errorf("%+v", cfg)
	}
	p := cfg.apps()["shop"].Purposes["avatar"]
	if p.Retention != 720*time.Hour || !p.KeepDeleted || !p.Uploaders.Users || p.Uploaders.Machines || p.Downloads != file.ToApp || !p.HasVariant("thumb", "image/png") {
		t.Errorf("%+v", p)
	}
	if v := cfg.variants()[imgproxy.Name{App: "shop", Purpose: "avatar", Variant: "thumb"}]; v.Width != 200 || v.Format != "webp" {
		t.Errorf("%+v", v)
	}
	// Consul, when its key is set, is a source.
	program, triggers := Program(lookup(map[string]string{"CRATE_CONSUL_KEY": "crate/config", "CRATE_CONSUL_ADDR": "127.0.0.1:1"}))
	if len(program.Sources) != 1 || len(triggers) != 1 {
		t.Errorf("consul: %+v %v", program, triggers)
	}
	if program, _ := Program(nil); len(program.Sources) != 0 {
		t.Error("consul without a key")
	}
	if _, err := WatchConfig([]string{"-config", filepath.Join(t.TempDir(), "none.toml")}, lookup(nil), &bytes.Buffer{}); err == nil {
		t.Error("watched a missing file")
	}
}

func TestWebhook(t *testing.T) {
	// One not enabled is not checked, and nothing is sent to it.
	cfg, err := load(t, with("app", `webhook = { url = "ftp://x", secrets = ["nope"], events = ["user.created"] }`), nil)
	if err != nil || len(cfg.endpoints()) != 0 {
		t.Errorf("%v %v", cfg.endpoints(), err)
	}
	const valid = `webhook = { enabled = true, url = "https://shop.test/hooks", secrets = ["whsec_c2VjcmV0c2VjcmV0c2VjcmV0"]`
	if cfg, err = load(t, with("app", valid+" }"), nil); err != nil {
		t.Fatal(err)
	}
	if ep := cfg.endpoints()["shop"]; !ep.Accepts("file.completed") || !ep.Accepts("file.deleted") || len(ep.Secrets) != 1 {
		t.Errorf("%+v", ep)
	}
	if cfg, err = load(t, with("app", valid+`, events = ["file.deleted"] }`), nil); err != nil {
		t.Fatal(err)
	}
	if ep := cfg.endpoints()["shop"]; ep.Accepts("file.completed") || !ep.Accepts("file.deleted") {
		t.Errorf("%+v", ep)
	}
}

func TestInvalid(t *testing.T) {
	again, _, _ := strings.Cut(minimal, "[auth]")
	for name, c := range map[string]struct{ config, want string }{
		"no apps":              {strings.Replace(minimal, again, "", 1), "apps"},
		"app twice":            {again + minimal, "apps[1].id"},
		"key twice":            {again + strings.Replace(minimal, `"shop"`, `"blog"`, 1), "apps[1].keys[0]"},
		"app ID":               {strings.Replace(minimal, `"shop"`, `"a/b"`, 1), "apps[0].id"},
		"foreign key":          {strings.Replace(minimal, "crate_sk_", "bell_sk_", 1), "apps[0].keys[0]"},
		"short key":            {strings.Replace(minimal, "KLMNOPQRSTUVWXYZ", "", 1), "apps[0].keys[0]"},
		"no limits":            {strings.Replace(minimal, "daily_bytes = 1000", "daily_bytes = 0", 1), "apps[0].limits"},
		"uploader":             {strings.Replace(minimal, `["users"]`, `["anyone"]`, 1), "uploaders[0]"},
		"nobody uploads":       {strings.Replace(minimal, `["users"]`, `[]`, 1), "uploaders"},
		"downloads":            {strings.Replace(minimal, `downloads = "app"`, `downloads = "all"`, 1), "downloads"},
		"SVG":                  {strings.Replace(minimal, "image/png", "image/svg+xml", 1), "never taken"},
		"HTML":                 {strings.Replace(minimal, "image/png", "text/html", 1), "never taken"},
		"type":                 {strings.Replace(minimal, "image/png", "PNG", 1), "content type"},
		"size":                 {strings.Replace(minimal, `"image/png" = 100`, `"image/png" = 0`, 1), "5 TiB"},
		"no types":             {strings.Replace(minimal, `{ "image/png" = 100 }`, `{}`, 1), "types"},
		"retention":            {with("purpose", `retention = "-1h"`), "retention"},
		"deleted uploaders":    {with("purpose", `on_uploader_deleted = "anonymize"`), "on_uploader_deleted"},
		"variants alone":       {with("purpose", thumb), "need an imgproxy"},
		"variants of no image": {strings.Replace(with("purpose", thumb), "image/png", "application/pdf", 1) + proxy, "need a type of images"},
		"variant":              {with("purpose", strings.Replace(thumb, "webp", "svg", 1)) + proxy, "variants.thumb.format"},
		"variant's name":       {with("purpose", strings.Replace(thumb, "thumb", `"a b"`, 1)) + proxy, "variants."},
		"imgproxy key":         {minimal + strings.Replace(proxy, "0011", "zz", 1), "imgproxy.key"},
		"webhook":              {with("app", `webhook = { enabled = true, url = "ftp://x", events = ["user.created"] }`), "apps[0].webhook.url"},
		"issuer":               {strings.Replace(minimal, "https://ward.test", "http://ward.test", 1), "auth.issuer"},
		"discovered ward":      {with("auth", `jwks_url = "disc:///ward-http/.well-known/jwks.json"`), "needs discovery.enabled"},
		"other service":        {with("auth", `jwks_url = "disc:///other/jwks.json"`), "auth.jwks_url"},
		"gateway secret":       {with("auth", `gateway_secrets = ["c2hvcnQ="]`), "auth.gateway_secrets[0]"},
		"public endpoint":      {with("storage", `public_endpoint = "s3"`), "storage.public_endpoint"},
		"address":              {minimal + "[upload]\nttl = \"13h\"\n", "upload.ttl"},
		"part":                 {minimal + "[upload]\npart_size = 1\n", "upload.part_size"},
		"single":               {minimal + "[upload]\nsingle_up_to = 0\n", "upload.single_up_to"},
		"complete":             {minimal + "[upload]\ncomplete_within = \"1m\"\n", "upload.complete_within"},
		"download":             {minimal + "[download]\nlifetime = \"167h\"\nwindow = \"2h\"\n", "168h together"},
		"window":               {minimal + "[download]\nlifetime = \"1s\"\nwindow = \"0s\"\n", "download.window"},
		"clean-up":             {minimal + "[clean_up]\nbatch = 0\n", "clean_up"},
		"webhooks":             {minimal + "[webhooks]\ntimeout = \"0s\"\n", "webhooks"},
		"events host":          {minimal + "[nats]\nurl = \"nats\"\n[events]\nenabled = true\n", "nats.url"},
		"ward's host":          {minimal + "[nats]\nurl = \"nats\"\n[ward.events]\nenabled = true\n", "nats.url"},
		"events":               {minimal + "[events]\nenabled = true\nstream = \"a b\"\nsubject_prefix = \"a.*\"\n", "events.stream"},
		"connections":          {strings.Replace(minimal, "[storage]", "max_open_conns = 2\n[storage]", 1) + "[events]\nenabled = true\n", "database.max_open_conns"},
		"ward's stream":        {minimal + "[ward.events]\nenabled = true\ngroup = \"a.b\"\n", "ward.events.group"},
		"ward's webhook":       {minimal + "[ward.webhook]\npath = \"x\"\nsecrets = [\"nope\"]\n", "ward.webhook.secrets[0]"},
		"another app's hook":   {minimal + "[ward.webhook]\napp_secrets = { blog = [\"whsec_c2VjcmV0c2VjcmV0c2VjcmV0\"] }\n", "app_secrets.blog"},
		"no listener for it":   {minimal + "[internal]\ndisabled = true\n[ward.webhook]\nsecrets = [\"whsec_c2VjcmV0c2VjcmV0c2VjcmV0\"]\n", "internal listener"},
		"listener":             {minimal + "[http]\naddr = \"x\"\n", "http.addr"},
		"console of an app":    {minimal + "[console]\napp = \"shop\"\n", "console.app"},
		"console app ID":       {minimal + "[console]\napp = \"a b\"\n", "console.app"},
		"origins alone":        {minimal + "[console]\ncors_origins = [\"https://console.test\"]\n", "console.app"},
		"origin":               {minimal + "[console]\napp = \"ops\"\ncors_origins = [\"https://*.test\"]\n", "console.cors_origins[0]"},
		"origin with a path":   {minimal + "[console]\napp = \"ops\"\ncors_origins = [\"https://console.test/\"]\n", "console.cors_origins[0]"},
		"no roles":             {minimal + "[console]\napp = \"ops\"\nadmin_roles = []\nviewer_roles = []\n", "console.admin_roles"},
		"empty role":           {minimal + "[console]\napp = \"ops\"\nviewer_roles = [\" \"]\n", "console.viewer_roles[0]"},
		"audit retention":      {minimal + "[console]\naudit_retention = \"-1h\"\n", "console.audit_retention"},
		"unknown setting":      {minimal + "[http]\nport = 1\n", "port"},
	} {
		if _, err := load(t, c.config, nil); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want %q in %v", name, c.want, err)
		}
	}
}
