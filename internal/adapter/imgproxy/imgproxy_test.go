package imgproxy

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/crate/internal/domain/file"
)

const (
	key  = "00112233445566778899aabbccddeeff"
	salt = "ffeeddccbbaa99887766554433221100"
)

// The example of https://docs.imgproxy.net/usage/signing_url.
func TestSign(t *testing.T) {
	s := &Signer{key: []byte("secret"), salt: []byte("hello")}
	if got := s.sign("/rs:fill:300:400:0/g:sm/aHR0cDovL2V4YW1w/bGUuY29tL2ltYWdl/cy9jdXJpb3NpdHku/anBn.png"); got != "oKfUtW34Dvo2BGQehJFR4Nr0_rIjOtdtzJ3QFsUcXH8" {
		t.Error(got)
	}
}

func TestAddress(t *testing.T) {
	s, err := New(Config{URL: "https://img.example.com/", Key: key, Salt: salt})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1800000000, 0)
	for options, v := range map[string]file.Variant{
		"/rs:fill:200:200/q:80/sm:1/exp:1800000000/": {Resize: "fill", Width: 200, Height: 200, Format: "webp", Quality: 80},
		"/rs:fit:64:0/sm:1/exp:1800000000/":          {Resize: "fit", Width: 64, Format: "png"},
	} {
		got := s.Address(file.State{App: "shop", Key: "u1/K", Bucket: "older"}, v, at)
		rest, ok := strings.CutPrefix(got, "https://img.example.com/")
		signature, path, _ := strings.Cut(rest, "/")
		if !ok || signature != s.sign("/"+path) || !strings.HasPrefix("/"+path, options) {
			t.Fatalf("%+v: %s", v, got)
		}
		source, _, _ := strings.Cut(strings.TrimPrefix("/"+path, options), ".")
		if b, err := base64.RawURLEncoding.DecodeString(source); err != nil || string(b) != "s3://older/shop/u1/K" {
			t.Errorf("source %s, %v", b, err)
		}
	}
}

func TestValidate(t *testing.T) {
	for name, c := range map[string]Config{
		"url": {URL: "img", Key: key, Salt: salt}, "query": {URL: "https://img/?a", Key: key, Salt: salt}, "key": {URL: "https://img", Key: "zz", Salt: salt},
		"salt": {URL: "https://img", Key: key, Salt: "00"}, "no url": {Key: key},
	} {
		if err := c.Validate(); err == nil {
			t.Errorf("%s passes", name)
		}
		if _, err := New(c); err == nil {
			t.Errorf("%s: a signer", name)
		}
	}
	if err := (Config{}).Validate(); err != nil {
		t.Error(err)
	}
}
