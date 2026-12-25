package main

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/luminyra/seal/safe"
)

func lookup(string) (string, bool) { return "", false }

func TestVersionAndKeygen(t *testing.T) {
	var out bytes.Buffer
	if err := run(t.Context(), []string{"version"}, &out, lookup); err != nil || strings.TrimSpace(out.String()) == "" {
		t.Fatalf("version: %q, %v", out.String(), err)
	}
	out.Reset()
	if err := run(t.Context(), []string{"keygen"}, &out, lookup); err != nil {
		t.Fatal(err)
	}
	if _, err := (safe.Config{Key: out.String()}).Keyring(); err != nil {
		t.Errorf("not a key of [secrets]: %v", err)
	}
}

func TestCheck(t *testing.T) {
	var out bytes.Buffer
	sample, err := os.ReadFile("../../deploy/crate.toml")
	if err != nil {
		t.Fatal(err)
	}
	// The sample needs a key, which dev.sh makes, and nothing else.
	if err := run(t.Context(), []string{"check", "-config", "../../deploy/crate.toml"}, &out, lookup); err == nil || !strings.Contains(err.Error(), "secrets.key") {
		t.Fatalf("sample: %v", err)
	}
	path := filepath.Join(t.TempDir(), "crate.toml")
	filled := strings.Replace(string(sample), `key = ""`, `key = "`+safe.GenerateKey()+`"`, 1)
	if err := os.WriteFile(path, []byte(filled), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), []string{"check", "-config", path}, &out, lookup); err != nil || !strings.Contains(out.String(), "configuration ok") {
		t.Fatalf("check: %q, %v", out.String(), err)
	}
	if err := run(t.Context(), []string{"check", "-h"}, &out, lookup); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("help: %v", err)
	}
	for _, args := range [][]string{{"check", "-config", filepath.Join(t.TempDir(), "none.toml")}, {"-config", filepath.Join(t.TempDir(), "none.toml")}, {"import"}, {"import", path}, {"user"}} {
		if err := run(t.Context(), args, &out, lookup); err == nil {
			t.Fatalf("%v without a file", args)
		}
	}
}
