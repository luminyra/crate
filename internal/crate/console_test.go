package crate

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/hail"
)

func TestConsole(t *testing.T) {
	cfg, err := load(t, minimal, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Off by default, with the roles that a console would need.
	if k := cfg.Console; k.App != "" || !slices.Equal(k.AdminRoles, []string{"crate.admin"}) || !slices.Equal(k.ViewerRoles, []string{"crate.viewer"}) || k.AuditRetention != 8760*time.Hour {
		t.Errorf("defaults: %+v", k)
	}
	cfg, err = load(t, minimal+"[console]\napp = \"ops\"\nviewer_roles = []\ncors_origins = [\"https://console.example.com\", \"http://localhost:5173\"]\n",
		map[string]string{"CRATE_CONSOLE_ADMIN_ROLES": "files"})
	if err != nil || !slices.Equal(cfg.Console.AdminRoles, []string{"files"}) || len(cfg.Console.ViewerRoles) != 0 || len(cfg.Console.CORSOrigins) != 2 {
		t.Errorf("%+v %v", cfg.Console, err)
	}
}

// The console shows how an app is set up, and nothing secret.
func TestConsoleApps(t *testing.T) {
	const topsecret = "topsecret"
	hook := hail.NewSecret().Encode()
	config := strings.Replace(with("purpose", thumb+"\nretention = \"720h\""), "#app\n",
		`name = "Shop"`+"\n"+`webhook = { enabled = true, url = "https://user:`+topsecret+`@hooks.shop.example/`+topsecret+`?key=`+topsecret+`", secrets = ["`+hook+`"] }`+"\n", 1)
	cfg, err := load(t, config+proxy, nil)
	if err != nil {
		t.Fatal(err)
	}
	apps := cfg.consoleApps()
	if len(apps) != 1 || apps[0].Name != "Shop" || apps[0].WebhookHost != "hooks.shop.example" || apps[0].Limits.Uploads != 10 || len(apps[0].Purposes) != 1 {
		t.Fatalf("%+v", apps)
	}
	if p := apps[0].Purposes[0]; p.Name != "avatar" || p.Retention != 720*time.Hour || p.Types["image/png"] != 100 || len(p.Made) != 1 || p.Made[0].Name != "thumb" || p.Made[0].Width != 200 {
		t.Errorf("%+v", p)
	}
	if shown := fmt.Sprintf("%+v", apps); strings.Contains(shown, topsecret) || strings.Contains(shown, hook) || strings.Contains(shown, "crate_sk_") {
		t.Errorf("a secret is shown: %s", shown)
	}
	// An endpoint that is not enabled gets nothing, so none is shown.
	if cfg, err = load(t, with("app", `webhook = { url = "https://shop.test" }`), nil); err != nil {
		t.Fatal(err)
	}
	if a := cfg.consoleApps()[0]; a.WebhookHost != "" || a.Name != "shop" {
		t.Errorf("%+v", a)
	}
}
