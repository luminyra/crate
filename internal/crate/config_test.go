package crate

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func lookup(env map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := env[k]; return v, ok }
}

const minimal = `
[secrets]
key = "a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s="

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
	cfg, err := load(t, with("storage", `buckets = ["archive"]`)+proxy, map[string]string{"CRATE_CLEAN_UP_BATCH": "7", "CRATE_STORAGE_PATH_STYLE": "true"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CleanUp.Batch != 7 || !cfg.Storage.PathStyle || cfg.Storage.Bucket != "files" || cfg.Upload.SingleUpTo != 64<<20 || cfg.Upload.PartSize != 16<<20 ||
		cfg.Upload.CompleteWithin != 24*time.Hour || cfg.Ward.Webhook.Path != "/hooks/ward" || cfg.Events.Enabled || cfg.hears() || cfg.HTTP.Addr != ":8080" {
		t.Errorf("%+v", cfg)
	}
	if got := cfg.Storage.buckets(); !slices.Equal(got, []string{"files", "archive"}) || !cfg.Imgproxy.Enabled() {
		t.Errorf("%v %+v", got, cfg.Imgproxy)
	}
	// Off by default, with the roles that a console would need.
	if k := cfg.Console; k.App != "" || !slices.Equal(k.AdminRoles, []string{"crate.admin"}) || !slices.Equal(k.SettingsRoles, []string{"crate.settings"}) ||
		!slices.Equal(k.ViewerRoles, []string{"crate.viewer"}) || k.AuditRetention != 8760*time.Hour {
		t.Errorf("console: %+v", k)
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

func TestInvalid(t *testing.T) {
	for name, c := range map[string]struct{ config, want string }{
		"no key":              {strings.Replace(minimal, "a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s=", "", 1), "secrets.key"},
		"key file":            {strings.Replace(minimal, "[secrets]\n", "[secrets]\nkey_file = \"/nowhere\"\n", 1), "secrets.key_file"},
		"an app":              {minimal + "[[apps]]\nid = \"shop\"\n", "apps"},
		"ward keys":           {minimal + "[ward.secret_keys]\nshop = \"sk_1\"\n", "secret_keys"},
		"private networks":    {minimal + "[webhooks]\nallow_private_networks = true\n", "allow_private_networks"},
		"the bucket again":    {with("storage", `buckets = ["files"]`), "storage.buckets[0]"},
		"a bucket twice":      {with("storage", `buckets = ["a", "a"]`), "storage.buckets[1]"},
		"a bucket of no name": {with("storage", `buckets = [""]`), "storage.buckets[0]"},
		"imgproxy key":        {minimal + strings.Replace(proxy, "0011", "zz", 1), "imgproxy.key"},
		"issuer":              {strings.Replace(minimal, "https://ward.test", "http://ward.test", 1), "auth.issuer"},
		"discovered ward":     {with("auth", `jwks_url = "disc:///ward-http/.well-known/jwks.json"`), "needs discovery.enabled"},
		"other service":       {with("auth", `jwks_url = "disc:///other/jwks.json"`), "auth.jwks_url"},
		"gateway secret":      {with("auth", `gateway_secrets = ["c2hvcnQ="]`), "auth.gateway_secrets[0]"},
		"public URL":          {with("storage", `public_url = "files"`), "storage.public_url"},
		"two public ones":     {with("storage", "public_url = \"https://files.example.com\"\npublic_endpoint = \"https://s3.example.com\""), "storage.public_url"},
		"public URL, buckets": {with("storage", "public_url = \"https://files.example.com\"\nbuckets = [\"archive\"]"), "storage.public_url"},
		"public endpoint":     {with("storage", `public_endpoint = "s3"`), "storage.public_endpoint"},
		"address":             {minimal + "[upload]\nttl = \"13h\"\n", "upload.ttl"},
		"part":                {minimal + "[upload]\npart_size = 1\n", "upload.part_size"},
		"single":              {minimal + "[upload]\nsingle_up_to = 0\n", "upload.single_up_to"},
		"complete":            {minimal + "[upload]\ncomplete_within = \"1m\"\n", "upload.complete_within"},
		"download":            {minimal + "[download]\nlifetime = \"167h\"\nwindow = \"2h\"\n", "168h together"},
		"window":              {minimal + "[download]\nlifetime = \"1s\"\nwindow = \"0s\"\n", "download.window"},
		"clean-up":            {minimal + "[clean_up]\nbatch = 0\n", "clean_up"},
		"webhooks":            {minimal + "[webhooks]\ntimeout = \"0s\"\n", "webhooks"},
		"events host":         {minimal + "[nats]\nurl = \"nats\"\n[events]\nenabled = true\n", "nats.url"},
		"ward's host":         {minimal + "[nats]\nurl = \"nats\"\n[ward.events]\nenabled = true\n", "nats.url"},
		"events":              {minimal + "[events]\nenabled = true\nstream = \"a b\"\nsubject_prefix = \"a.*\"\n", "events.stream"},
		"connections":         {strings.Replace(minimal, "[storage]", "max_open_conns = 2\n[storage]", 1) + "[events]\nenabled = true\n", "database.max_open_conns"},
		"ward's stream":       {minimal + "[ward.events]\nenabled = true\ngroup = \"a.b\"\n", "ward.events.group"},
		"ward's webhook":      {minimal + "[ward.webhook]\npath = \"x\"\nsecrets = [\"nope\"]\n", "ward.webhook.secrets[0]"},
		"no listener for it":  {minimal + "[internal]\ndisabled = true\n[ward.webhook]\nsecrets = [\"whsec_c2VjcmV0c2VjcmV0c2VjcmV0\"]\n", "internal listener"},
		"listener":            {minimal + "[http]\naddr = \"x\"\n", "http.addr"},
		"console app ID":      {minimal + "[console]\napp = \"a b\"\n", "console.app"},
		"origins alone":       {minimal + "[console]\ncors_origins = [\"https://console.test\"]\n", "console.app"},
		"origin":              {minimal + "[console]\napp = \"ops\"\ncors_origins = [\"https://*.test\"]\n", "console.cors_origins[0]"},
		"origin with a path":  {minimal + "[console]\napp = \"ops\"\ncors_origins = [\"https://console.test/\"]\n", "console.cors_origins[0]"},
		"no roles":            {minimal + "[console]\napp = \"ops\"\nadmin_roles = []\nsettings_roles = []\nviewer_roles = []\n", "console.admin_roles"},
		"empty role":          {minimal + "[console]\napp = \"ops\"\nviewer_roles = [\" \"]\n", "console.viewer_roles[0]"},
		"audit retention":     {minimal + "[console]\naudit_retention = \"-1h\"\n", "console.audit_retention"},
		"unknown setting":     {minimal + "[http]\nport = 1\n", "port"},
	} {
		if _, err := load(t, c.config, nil); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want %q in %v", name, c.want, err)
		}
	}
}
