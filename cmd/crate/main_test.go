package main

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lookup(string) (string, bool) { return "", false }

func TestVersionAndKey(t *testing.T) {
	var out bytes.Buffer
	if err := run(t.Context(), []string{"version"}, &out, lookup); err != nil || strings.TrimSpace(out.String()) == "" {
		t.Fatalf("version: %q, %v", out.String(), err)
	}
	out.Reset()
	if err := run(t.Context(), []string{"key"}, &out, lookup); err != nil || !strings.HasPrefix(out.String(), "crate_sk_") || len(strings.TrimSpace(out.String())) != 35 {
		t.Fatalf("key: %q, %v", out.String(), err)
	}
}

func TestCheck(t *testing.T) {
	var out bytes.Buffer
	sample, err := os.ReadFile("../../deploy/crate.toml")
	if err != nil {
		t.Fatal(err)
	}
	// The sample needs its app filled in, and nothing else.
	if err := run(t.Context(), []string{"check", "-config", "../../deploy/crate.toml"}, &out, lookup); err == nil || !strings.Contains(err.Error(), "apps[0].id") {
		t.Fatalf("sample: %v", err)
	}
	path := filepath.Join(t.TempDir(), "crate.toml")
	filled := strings.Replace(strings.Replace(string(sample), `id = ""`, `id = "shop"`, 1), "keys = []", `keys = ["crate_sk_ABCDEFGHIJKLMNOPQRSTUVWXYZ"]`, 1)
	if err := os.WriteFile(path, []byte(filled), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), []string{"check", "-config", path}, &out, lookup); err != nil || !strings.Contains(out.String(), "configuration ok: 1 apps") {
		t.Fatalf("check: %q, %v", out.String(), err)
	}
	if err := run(t.Context(), []string{"check", "-h"}, &out, lookup); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("help: %v", err)
	}
	for _, args := range [][]string{{"check", "-config", filepath.Join(t.TempDir(), "none.toml")}, {"-config", filepath.Join(t.TempDir(), "none.toml")}} {
		if err := run(t.Context(), args, &out, lookup); err == nil {
			t.Fatalf("%v without a file", args)
		}
	}
}
