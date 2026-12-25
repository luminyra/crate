// Package rpc serves crate.v1.FileService, for an app's users and machines with
// ward's access tokens or a gateway's signed identity, and
// crate.v1.BackendService, for the app's backends with crate's keys, and, when
// the console is configured, crate.admin.v1.AdminService, for its operators,
// over gRPC and, through trans's gateway, HTTP/JSON.
package rpc

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"log/slog"
	"slices"
	"strings"

	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/seal"
	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rpc/mw"
	ward "github.com/luminyra/ward/sdk"
)

// ErrorDomain qualifies crate's error reasons.
const ErrorDomain trans.Domain = "crate.luminyra.dev"

// KeyPrefix starts every key of an app's backends.
const KeyPrefix = "crate_sk_"

var (
	errNoApp      = ErrorDomain.Error(trans.PermissionDenied, "CRATE_UNKNOWN_APP", "The token is for no app that crate serves.")
	errNotBackend = ErrorDomain.Error(trans.PermissionDenied, "CRATE_FORBIDDEN", "Only an app's backend, with one of its keys, may do that.")
	errBackend    = ErrorDomain.Error(trans.PermissionDenied, "CRATE_FORBIDDEN", "An app's backend calls BackendService.")
	errSubject    = ErrorDomain.Error(trans.PermissionDenied, "CRATE_FORBIDDEN", "The caller's ID cannot own files.")
	errUnknownKey = ErrorDomain.Error(trans.Unauthenticated, "CRATE_UNAUTHENTICATED", "The key is not one of crate's.")
)

// ToPublic turns crate's domain errors into trans errors, whose reason is the
// error's CRATE_ code and whose message is its public one. Other errors pass,
// and trans hides them.
var ToPublic = ErrorDomain.MapCodes(map[string]trans.Code{
	"CRATE_INVALID_ARGUMENT":    trans.InvalidArgument,
	"CRATE_UNKNOWN_APP":         trans.NotFound,
	"CRATE_UNKNOWN_PURPOSE":     trans.InvalidArgument,
	"CRATE_PURPOSE_FORBIDDEN":   trans.PermissionDenied,
	"CRATE_TYPE_NOT_ALLOWED":    trans.InvalidArgument,
	"CRATE_TOO_LARGE":           trans.InvalidArgument,
	"CRATE_DAILY_LIMIT":         trans.ResourceExhausted,
	"CRATE_NOT_UPLOADED":        trans.FailedPrecondition,
	"CRATE_ALREADY_COMPLETED":   trans.FailedPrecondition,
	"CRATE_NOT_FOUND":           trans.NotFound,
	"CRATE_NOT_YOURS":           trans.PermissionDenied,
	"CRATE_UPLOADER_DELETED":    trans.FailedPrecondition,
	"CRATE_STORAGE_UNAVAILABLE": trans.Unavailable,
})

// ForwardHeaders are the headers that the HTTP gateway passes on to the RPCs: a
// gateway's signed identity.
var ForwardHeaders = slices.Clone(ward.GatewayHeaders)

// Auth authenticates calls: an app's backend by one of the app's keys, and a
// user or machine by ward's access token, or by the Identity-* headers that a
// gateway signed, when the verifier has gateway secrets.
type Auth struct {
	apps     []string
	verifier *ward.Verifier
	// hashes are those of the keys, by which the app is found.
	hashes map[[sha256.Size]byte]string
}

// NewAuth returns an Auth that knows the keys of each app.
func NewAuth(keys map[string][]string, verifier *ward.Verifier) *Auth {
	a := &Auth{verifier: verifier, hashes: map[[sha256.Size]byte]string{}}
	for app, list := range keys {
		a.apps = append(a.apps, app)
		for _, k := range list {
			a.hashes[sha256.Sum256([]byte(k))] = app
		}
	}
	return a
}

type backendKey struct{}

// app returns the app of a key, comparing hashes in constant time.
func (a *Auth) app(key string) (string, bool) {
	sum := sha256.Sum256([]byte(key))
	for h, app := range a.hashes {
		if subtle.ConstantTimeCompare(h[:], sum[:]) == 1 {
			return app, true
		}
	}
	return "", false
}

// Authenticate fits mw.Authenticate.
func (a *Auth) Authenticate(ctx context.Context, authorization string) (context.Context, error) {
	if key, ok := strings.CutPrefix(authorization, "Bearer "); ok && strings.HasPrefix(key, KeyPrefix) {
		app, ok := a.app(key)
		if !ok {
			return ctx, errUnknownKey
		}
		return context.WithValue(ctx, backendKey{}, app), nil
	}
	return a.verifier.Authenticate(ctx, authorization)
}

// Authorize fits mw.Authorize. Which service a backend or a user may call, the
// methods check.
func (a *Auth) Authorize(ctx context.Context, scopes ...string) error {
	if _, ok := ctx.Value(backendKey{}).(string); ok {
		return nil
	}
	return seal.RequireScopes(ctx, scopes...)
}

// Backend returns the caller of BackendService.
func (a *Auth) Backend(ctx context.Context) (files.Caller, error) {
	app, ok := ctx.Value(backendKey{}).(string)
	if !ok {
		return files.Caller{}, errNotBackend
	}
	return files.Caller{App: app, Backend: true}, nil
}

// Caller returns the user or machine that calls FileService.
func (a *Auth) Caller(ctx context.Context) (files.Caller, error) {
	if _, ok := ctx.Value(backendKey{}).(string); ok {
		return files.Caller{}, errBackend
	}
	id, ok := ward.FromContext(ctx)
	if !ok || !slices.Contains(a.apps, id.AppID) {
		return files.Caller{}, errNoApp
	}
	if !file.ValidUploader(id.UserID) || id.UserID == file.Backend {
		return files.Caller{}, errSubject
	}
	return files.Caller{App: id.AppID, ID: id.UserID, Machine: id.IsMachine()}, nil
}

// Middleware returns the server's middleware: authentication, the request log,
// authorization and the error mapping. operators, when not nil, has its own for
// AdminService, whose credentials work nowhere else and which takes no others.
func Middleware(auth *Auth, operators *Operators, logger *slog.Logger) []mw.Server {
	apps := []mw.Server{
		mw.Authenticate(auth.Authenticate),
		mw.Log(logger, mw.LogConfig{}),
		mw.Authorize(auth.Authorize),
		mw.MapErrors(ToPublic),
	}
	if operators == nil {
		return apps
	}
	return []mw.Server{split(operators.middleware(logger), apps)}
}
