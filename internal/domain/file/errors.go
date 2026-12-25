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
	ErrTypeNotAllowed   = sentinel("CRATE_TYPE_NOT_ALLOWED", "The purpose does not take files of this type.")
	ErrTooLarge         = sentinel("CRATE_TOO_LARGE", "The file is larger than the purpose takes of its type.")
	ErrLimited          = sentinel("CRATE_DAILY_LIMIT", "You have uploaded too much today. Try again tomorrow.")
	ErrNotUploaded      = sentinel("CRATE_NOT_UPLOADED", "The file is not there, or is not the one announced.")
	ErrCompleted        = sentinel("CRATE_ALREADY_COMPLETED", "The upload is already completed.")
	ErrNotFound         = sentinel("CRATE_NOT_FOUND", "No such file.")
	ErrNotYours         = sentinel("CRATE_NOT_YOURS", "The file belongs to someone else.")
	ErrUploaderDeleted  = sentinel("CRATE_UPLOADER_DELETED", "The user or machine was deleted.")
	ErrUnavailable      = sentinel("CRATE_STORAGE_UNAVAILABLE", "The storage does not answer. Try again later.")
)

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
	return ok && strings.HasPrefix(code, "CRATE_") && !errors.Is(err, ErrUnavailable)
}
