package file

import (
	"errors"
	"strings"

	"github.com/luminyra/errs"
)

// The errors of the domain. Each has a stable code, the reason of an API
// error, and a message meant for whoever reads the response.
var (
	ErrInvalid          = sentinel("CRATE_INVALID_ARGUMENT", "The request is invalid.")
	ErrUnknownPurpose   = sentinel("CRATE_UNKNOWN_PURPOSE", "The app has no purpose of that name.")
	ErrUnknownApp       = sentinel("CRATE_UNKNOWN_APP", "crate serves no app of that ID.")
	ErrPurposeForbidden = sentinel("CRATE_PURPOSE_FORBIDDEN", "The purpose takes no files from you.")
	ErrPurposeClosed    = sentinel("CRATE_PURPOSE_CLOSED", "The purpose takes no more files.")
	ErrTypeNotAllowed   = sentinel("CRATE_TYPE_NOT_ALLOWED", "The purpose does not take files of this type.")
	ErrTooLarge         = sentinel("CRATE_TOO_LARGE", "The file is larger than the purpose takes of its type.")
	ErrLimited          = sentinel("CRATE_DAILY_LIMIT", "You have uploaded too much today. Try again tomorrow.")
	ErrNotUploaded      = sentinel("CRATE_NOT_UPLOADED", "The file is not there, or is not the one announced.")
	ErrCompleted        = sentinel("CRATE_ALREADY_COMPLETED", "The upload is already completed.")
	ErrNotFound         = sentinel("CRATE_NOT_FOUND", "No such file.")
	ErrNotYours         = sentinel("CRATE_NOT_YOURS", "The file belongs to someone else.")
	ErrUploaderDeleted  = sentinel("CRATE_UPLOADER_DELETED", "The user or machine was deleted.")
	ErrUnavailable      = sentinel("CRATE_STORAGE_UNAVAILABLE", "The storage does not answer. Try again later.")

	// ErrUnknownKey marks a key, and ErrNoWebhook a webhook, that an app does
	// not have.
	ErrUnknownKey = sentinel("CRATE_UNKNOWN_KEY", "The app has no such key.")
	ErrNoWebhook  = sentinel("CRATE_NO_WEBHOOK", "The app has no webhook.")
	// ErrAppExists refuses to add an app that crate serves already, ErrAppInUse
	// to delete one of whose uploaders something is kept, and ErrPurposeInUse to
	// remove a purpose that has files, or to open one whose files were for the
	// backend alone.
	ErrAppExists    = sentinel("CRATE_APP_EXISTS", "crate serves the app already.")
	ErrAppInUse     = sentinel("CRATE_APP_IN_USE", "The app has uploaded files. Turn it off instead.")
	ErrPurposeInUse = sentinel("CRATE_PURPOSE_IN_USE", "The purpose has files, so it can be neither removed nor renamed. Close it instead: it takes no more files then.")
	// ErrAppUnusable refuses what is of an app whose settings cannot be read, for
	// the caller to try again.
	ErrAppUnusable = sentinel("CRATE_APP_UNUSABLE", "The settings of the app cannot be read, so crate cannot serve it now. Try again later.")
	// ErrSettingsChanged refuses a change of settings that somebody else changed
	// since they were read.
	ErrSettingsChanged = sentinel("CRATE_SETTINGS_CHANGED", "The settings were changed meanwhile. Read them again.")
	// ErrWardUnavailable marks a check that needs ward's answer.
	ErrWardUnavailable = sentinel("CRATE_WARD_UNAVAILABLE", "ward did not answer, so this could not be checked. Try again.")
)

// InternalAddress refuses a setting whose address crate does not call. It
// matches ErrInvalid, with a code of its own.
func InternalAddress(field string) error {
	const message = "The address is in an internal network, which crate does not call unless webhooks.allow_networks in its configuration lists it."
	return errs.Wrap(ErrInvalid, message, errs.Code.Attr("CRATE_INTERNAL_ADDRESS"), errs.Public.Attr(message), Field.Attr(field))
}

// Field names the request field an error is about.
const Field errs.Key[string] = "field"

func sentinel(code, public string) error {
	return errs.Sentinel(code, errs.Code.Attr(code), errs.Public.Attr(public))
}

// Invalid returns an error matching ErrInvalid about field, with message
// for whoever reads the response.
func Invalid(field, message string) error {
	return errs.Wrap(ErrInvalid, message, errs.Public.Attr(message), Field.Attr(field))
}

// Refusal reports whether err says that a call broke a rule of the domain,
// rather than that something failed.
func Refusal(err error) bool {
	code, ok := errs.Code.Outer(err)
	return ok && strings.HasPrefix(code, "CRATE_") && !errors.Is(err, ErrUnavailable) && !errors.Is(err, ErrWardUnavailable) && !errors.Is(err, ErrAppUnusable)
}
