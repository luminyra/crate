package crate

import (
	"errors"
	"testing"

	"github.com/luminyra/conf/stored"
	"github.com/luminyra/crate/internal/application/settings"
	"github.com/luminyra/seal/safe"
)

// The ward keys that crate sealed before ward's SDK did it still open, and in no
// other app's row. sealed is what the code of then made.
func TestWardKeySealedBefore(t *testing.T) {
	const sealed = "cenc1:1:jP_wmaq4vLMhDydAgwrZGCvb0c09MI6Eu575cGEEwWrrhvidzgkosizm3k2yeOfnX_cBGlFbooRN3uvOWQ"
	cfg := Config{Secrets: safe.Config{Key: "a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s="}}
	keys, err := cfg.keyring()
	if err != nil {
		t.Fatal(err)
	}
	if key, err := (settings.App{ID: "shop", WardKey: sealed}).OpenWardKey(keys); err != nil || key != "rk_sealed-by-crate" {
		t.Errorf("%q, %v", key, err)
	}
	if _, err := (settings.App{ID: "blog", WardKey: sealed}).OpenWardKey(keys); !errors.Is(err, stored.ErrSealed) {
		t.Errorf("in another app's row: %v", err)
	}
	a := settings.App{ID: "shop"}
	if err := a.SealWardKey(keys, "rk_new"); err != nil || a.WardKeyHint != stored.Hint("rk_new") {
		t.Fatalf("hint %q, %v", a.WardKeyHint, err)
	}
	if values, err := (stored.Values{Sealed: a.WardKey}).Secrets(keys, stored.Binding("ward", "shop")); err != nil || values["ward_key"] != "rk_new" {
		t.Errorf("the code of before reads %v, %v", values, err)
	}
}
