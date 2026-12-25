package rpc

import (
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/crate/internal/application/console"
	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/application/settings"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/silo"
	"github.com/luminyra/trans/rpc"
	ward "github.com/luminyra/ward/sdk"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const (
	shopKey = "crate_sk_shopshopshopshopshopshop12"
	blogKey = "crate_sk_blogblogblogblogblogblog12"
)

func reason(err error) string {
	for _, d := range status.Convert(rpc.Public(err)).Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok && info.GetDomain() == string(ErrorDomain) {
			return info.GetReason()
		}
	}
	return ""
}

// served are the keys of the apps that are served; one without any cannot be.
type served map[string][]string

func (s served) Serve(app string) error {
	switch keys, ok := s[app]; {
	case !ok:
		return file.ErrUnknownApp
	case len(keys) == 0:
		return file.ErrAppUnusable
	}
	return nil
}

func (s served) Key(digest string) (string, bool) {
	for app, keys := range s {
		if slices.ContainsFunc(keys, func(k string) bool { return settings.Digest(k) == digest }) {
			return app, true
		}
	}
	return "", false
}

func TestKeys(t *testing.T) {
	a := &Auth{Apps: served{"shop": {"crate_sk_old", shopKey}, "blog": {blogKey}}}
	for key, app := range map[string]string{shopKey: "shop", "crate_sk_old": "shop", blogKey: "blog"} {
		ctx, err := a.Authenticate(t.Context(), "Bearer "+key)
		if err != nil {
			t.Fatal(err)
		}
		if c, err := a.Backend(ctx); err != nil || c != (files.Caller{App: app, Backend: true}) {
			t.Errorf("%s: %+v, %v", app, c, err)
		}
		if err := a.Authorize(ctx, "any"); err != nil {
			t.Error(err)
		}
		// A backend acts for no user by its key alone.
		if _, err := a.Caller(ctx); reason(err) != "CRATE_FORBIDDEN" {
			t.Errorf("FileService with a key: %v", err)
		}
	}
	if _, err := a.Authenticate(t.Context(), "Bearer crate_sk_unknown"); reason(err) != "CRATE_UNAUTHENTICATED" {
		t.Error(err)
	}
	if _, err := a.Backend(t.Context()); reason(err) != "CRATE_FORBIDDEN" {
		t.Error(err)
	}
	if _, err := a.Caller(t.Context()); reason(err) != "CRATE_UNKNOWN_APP" {
		t.Error(err)
	}
}

// A caller behind a gateway is the one whose identity it signed, unchanged
// since.
func TestGatewayIdentity(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	auth := func(secrets ...string) *Auth {
		v, err := ward.NewVerifier(ward.VerifierConfig{Issuer: "https://ward.test", Apps: []string{"shop"}, JWKSURL: "http://127.0.0.1:1/jwks", GatewaySecrets: secrets})
		if err != nil {
			t.Fatal(err)
		}
		return &Auth{Apps: served{"shop": {shopKey}}, Verifier: v}
	}
	signer, err := pass.NewSigner(pass.SignerConfig{Secret: secret})
	if err != nil {
		t.Fatal(err)
	}
	sign := func(subject, app string) metadata.MD {
		md := metadata.MD{}
		if err := signer.Write(ward.MetadataCarrier(md), pass.Identity{Subject: subject, App: app, AuthMethod: "jwt", Scopes: []string{"files"}}); err != nil {
			t.Fatal(err)
		}
		return md
	}
	a := auth(base64.StdEncoding.EncodeToString(secret))
	caller := func(md metadata.MD) (files.Caller, context.Context, error) {
		ctx, err := a.Authenticate(metadata.NewIncomingContext(t.Context(), md), "")
		if err != nil {
			return files.Caller{}, ctx, err
		}
		c, err := a.Caller(ctx)
		return c, ctx, err
	}
	md := sign("alice", "shop")
	for k := range md {
		if !slices.ContainsFunc(ForwardHeaders, func(h string) bool { return strings.EqualFold(h, k) }) {
			t.Errorf("%s is not forwarded", k)
		}
	}
	c, ctx, err := caller(md)
	if err != nil || c != (files.Caller{App: "shop", ID: "alice"}) {
		t.Errorf("%+v, %v", c, err)
	}
	if err := a.Authorize(ctx, "files"); err != nil {
		t.Error(err)
	}
	if err := a.Authorize(ctx, "other"); err == nil {
		t.Error("a scope that was not signed is allowed")
	}
	if _, err := a.Backend(ctx); reason(err) != "CRATE_FORBIDDEN" {
		t.Errorf("BackendService with an identity: %v", err)
	}
	machine := "machine_01234567-89ab-7def-8123-456789abcdef"
	if c, _, err := caller(sign(machine, "shop")); err != nil || !c.Machine || c.ID != machine {
		t.Errorf("a machine: %+v, %v", c, err)
	}
	if _, _, err := caller(sign("alice", "blog")); err == nil {
		t.Error("an app that crate does not serve")
	}
	for _, id := range []string{"backend", "a/b"} {
		if _, _, err := caller(sign(id, "shop")); reason(err) != "CRATE_FORBIDDEN" {
			t.Errorf("%s: %v", id, err)
		}
	}
	forged := md.Copy()
	forged.Set(pass.HeaderSubject, "mallory")
	if _, _, err := caller(forged); err == nil {
		t.Error("a changed subject passes")
	}
	// Without gateway secrets, the headers mean nothing.
	if _, err := auth().Authenticate(metadata.NewIncomingContext(t.Context(), md), ""); err == nil {
		t.Error("an identity was read without a gateway secret")
	}
}

func TestPageToken(t *testing.T) {
	want := files.Cursor{CompletedAt: time.Date(2026, 12, 24, 8, 0, 0, 123456000, time.UTC), Key: "u1/K"}
	if got, err := cursorOf(pageToken(want)); err != nil || got != want {
		t.Errorf("%+v, %v", got, err)
	}
	if got, err := cursorOf(""); err != nil || got != (files.Cursor{}) || pageToken(got) != "" {
		t.Errorf("%+v, %v", got, err)
	}
	for _, bad := range []string{"!", base64.RawURLEncoding.EncodeToString([]byte("x u1/K")), base64.RawURLEncoding.EncodeToString([]byte("2026-12-24T08:00:00Z x"))} {
		if _, err := cursorOf(bad); reason(ToPublic(err)) != "CRATE_INVALID_ARGUMENT" {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestPositionToken(t *testing.T) {
	at := time.Date(2026, 12, 24, 8, 0, 0, 123456000, time.UTC)
	for order, want := range map[console.Order]console.Position{
		console.Newest: {CreatedAt: at, Key: "u1/K"}, console.Largest: {Size: 7, Key: "u1/K"},
	} {
		token := positionToken(console.Position{CreatedAt: at, Size: 7, Key: "u1/K"}, order)
		if got, err := positionOf(token, order); err != nil || got != want {
			t.Errorf("%+v, %v", got, err)
		}
		// A token of one order is none of the other.
		if _, err := positionOf(token, 1-order); reason(ToPublic(err)) != "CRATE_INVALID_ARGUMENT" {
			t.Error(err)
		}
	}
	if got, err := positionOf("", console.Newest); err != nil || got.Key != "" || positionToken(got, console.Newest) != "" {
		t.Errorf("%+v, %v", got, err)
	}
}

// An operator who names no app of crate's is told so, while a token of no app
// is still refused.
func TestUnknownApp(t *testing.T) {
	if err := rpc.Public(ToPublic(file.ErrUnknownApp)); status.Code(err) != codes.NotFound || reason(err) != "CRATE_UNKNOWN_APP" {
		t.Error(err)
	}
	if err := rpc.Public(ToPublic(errNoApp)); status.Code(err) != codes.PermissionDenied || reason(err) != "CRATE_UNKNOWN_APP" {
		t.Error(err)
	}
}

// What the storage answered stays in the log.
func TestStorageUnavailable(t *testing.T) {
	err := rpc.Public(ToPublic(fmt.Errorf("%w: %w", file.ErrUnavailable, &silo.Error{StatusCode: 503, Code: "SlowDown", Key: "shop/u1/K"})))
	if reason(err) != "CRATE_STORAGE_UNAVAILABLE" || status.Code(err) != codes.Unavailable || strings.Contains(err.Error(), "SlowDown") {
		t.Error(err)
	}
}
