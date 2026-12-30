// Package rpc serves crate.v1.FileService, for an app's users and machines with
// ward's access tokens or a gateway's signed identity, and
// crate.v1.BackendService, for the app's backends with crate's keys, and, when
// the console is configured, crate.admin.v1.AdminService, for its operators,
// over gRPC and, through trans's gateway, HTTP/JSON.
package rpc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/application/settings"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/seal"
	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rpc/mw"
	ward "github.com/luminyra/ward/sdk/go"
	"github.com/luminyra/ward/sdk/go/apps"
)

// ErrorDomain qualifies crate's error reasons.
const ErrorDomain trans.Domain = "crate.luminyra.dev"

var (
	errNoApp      = ErrorDomain.Error(trans.PermissionDenied, "CRATE_UNKNOWN_APP", "The token is for no app that crate serves.")
	errUnusable   = ErrorDomain.Error(trans.Unavailable, "CRATE_APP_UNUSABLE", "The settings of the app cannot be read, so crate cannot serve it now. Try again later.")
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
	"CRATE_PURPOSE_CLOSED":      trans.FailedPrecondition,
	"CRATE_UNKNOWN_KEY":         trans.NotFound,
	"CRATE_NO_WEBHOOK":          trans.NotFound,
	"CRATE_APP_EXISTS":          trans.AlreadyExists,
	"CRATE_APP_IN_USE":          trans.FailedPrecondition,
	"CRATE_PURPOSE_IN_USE":      trans.FailedPrecondition,
	"CRATE_APP_UNUSABLE":        trans.Unavailable,
	"CRATE_SETTINGS_CHANGED":    trans.Aborted,
	"CRATE_WARD_UNAVAILABLE":    trans.Unavailable,
	"CRATE_INTERNAL_ADDRESS":    trans.InvalidArgument,
})

// ForwardHeaders are the headers that the HTTP gateway passes on to the RPCs: a
// gateway's signed identity.
var ForwardHeaders = slices.Clone(ward.GatewayHeaders)

// Apps are the apps that crate serves at the moment, as *live.Settings.
type Apps interface {
	// Serve returns nil when crate serves an app now, file.ErrAppUnusable when it
	// cannot, and file.ErrUnknownApp when it does not.
	Serve(app string) error
	// Key returns the app whose key has the digest that apps.KeyDigest makes.
	Key(digest string) (app string, ok bool)
}

// Verifier checks the access tokens of the apps that crate serves, or the
// Identity-* headers that a gateway signed, as *apps.Verifier of ward's SDK.
type Verifier interface {
	Authenticate(ctx context.Context, authorization string) (context.Context, error)
}

// Auth authenticates calls: an app's backend by one of the app's keys, and a
// user or machine by ward's access token, or by the Identity-* headers that a
// gateway signed, when the verifier has gateway secrets.
type Auth struct {
	Apps     Apps
	Verifier Verifier
}

type backendKey struct{}

// serve returns why crate does not serve an app now, as callers are told.
func (a *Auth) serve(app string) error {
	err := a.Apps.Serve(app)
	switch {
	case errors.Is(err, file.ErrUnknownApp):
		return errNoApp
	case errors.Is(err, file.ErrAppUnusable):
		return errUnusable
	}
	return err
}

// Authenticate fits mw.Authenticate.
func (a *Auth) Authenticate(ctx context.Context, authorization string) (context.Context, error) {
	scheme, key, _ := strings.Cut(authorization, " ")
	if !strings.EqualFold(scheme, "Bearer") || !strings.HasPrefix(key, settings.KeyPrefix) {
		ctx, err := a.Verifier.Authenticate(ctx, authorization)
		if errors.Is(err, apps.ErrNotServed) {
			err = fmt.Errorf("%w: %w", errNoApp, err)
		}
		return ctx, err
	}
	// The digest of a random key tells nothing of the key, so that looking it up
	// needs no constant time.
	app, ok := a.Apps.Key(apps.KeyDigest(key))
	if !ok {
		return ctx, errUnknownKey
	}
	if err := a.serve(app); err != nil {
		return ctx, err
	}
	return context.WithValue(ctx, backendKey{}, app), nil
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
	if !ok {
		return files.Caller{}, errNoApp
	}
	if err := a.serve(id.AppID); err != nil {
		return files.Caller{}, err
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
	return []mw.Server{mw.UnaryService(adminPrefix, operators.middleware(logger), apps, errNotOperator)}
}
