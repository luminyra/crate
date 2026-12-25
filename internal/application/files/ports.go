// Package files holds crate's use cases: allowing, completing and deleting
// uploads, giving out addresses, listing and counting files, and cleaning up
// after what was abandoned, deleted or has expired. They are writ commands and
// queries, one command to a file.
package files

import (
	"context"
	"time"

	"github.com/luminyra/crate/internal/domain/file"
)

// Store keeps the files and the counters of their uploaders. Every method
// joins the transaction of its context.
type Store interface {
	// Load returns a file, or an error matching file.ErrNotFound.
	Load(ctx context.Context, id file.ID) (*file.File, error)
	// Save writes a file, guarded by the version it was loaded at, and
	// tracks its events. A lost race is an error matching writ.ErrConflict.
	Save(ctx context.Context, f *file.File) error

	// Unchanged keeps the rules of an app from changing until the transaction
	// ends, and reports whether they are still those of revision. If not it
	// fails with file.ErrSettingsChanged, and with file.ErrUnknownApp once the
	// app was deleted.
	Unchanged(ctx context.Context, app string, revision int64) error
	// Admit locks the uploader's counters until the transaction ends and,
	// with limits, counts an upload of size bytes at now. It fails with
	// file.ErrLimited when that would exceed limits, and with
	// file.ErrUploaderDeleted once the uploader is closed. Of uploads at the
	// same time, each sees those before it.
	Admit(ctx context.Context, app, uploader string, size int64, limits *file.Limits, now time.Time) error
	// Hold adds to what the uploader's completed files hold.
	Hold(ctx context.Context, app, uploader string, files, bytes int64) error
	// Count adds what just became of a file, which is in s, to the counters
	// that operators see: an upload that was allowed, completed, or deleted.
	// Call it after every other change of a transaction to a file or its
	// uploader, since many wait for the same counters.
	Count(ctx context.Context, s file.State) error
	// Close lets an uploader upload no more, for good. Once it returns, every
	// upload admitted before is committed.
	Close(ctx context.Context, app, uploader string, now time.Time) error
	// Usage returns what one uploader's completed files hold, or, without an
	// uploader, those of the app.
	Usage(ctx context.Context, app, uploader string) (file.Usage, error)

	// Purposes returns the purposes of an uploader's files that are not
	// deleted, and Open the keys of up to limit of those of one purpose.
	Purposes(ctx context.Context, app, uploader string) ([]string, error)
	Open(ctx context.Context, app, uploader, purpose string, limit int) ([]string, error)
	// Ready returns those of keys that name a completed file which has not
	// expired at now, in any order.
	Ready(ctx context.Context, app string, keys []string, now time.Time) ([]file.State, error)
	// List returns up to limit completed files that have not expired at now,
	// the last completed first, from after q.After on.
	List(ctx context.Context, q ListFiles, limit int, now time.Time) ([]file.State, error)

	// Due claims up to limit files that the clean-up has to look at: it moves
	// them to now+hold, so that no other replica takes them meanwhile, and
	// one whose clean-up fails is tried again then.
	Due(ctx context.Context, now time.Time, limit int, hold time.Duration) ([]file.ID, error)
	// Later moves a deleted file's clean-up to at, and Forget drops it.
	Later(ctx context.Context, id file.ID, at time.Time) error
	Forget(ctx context.Context, id file.ID) error
}

// Address is a request that anyone who holds it can send to the storage,
// without credentials, until it expires. Never log its URL.
type Address struct {
	Method, URL string
	// Headers must be sent with exactly these values.
	Headers   map[string]string
	ExpiresAt time.Time
}

// Object is what the storage holds at a key.
type Object struct {
	ContentType string
	Size        int64
}

// Storage is the object storage. Signing addresses reaches no network. The
// methods that do fail with file.ErrUnavailable when the storage does not
// answer as it should.
type Storage interface {
	// PartAddress returns where to send a part of a pending file, of exactly
	// its size, for ttl.
	PartAddress(s file.State, p file.Part, ttl time.Duration) (Address, error)
	// DownloadAddress returns where a completed file is, to be served under
	// its content type and name. It is the same for a while, so that it can be
	// cached: by anyone when shared, else by who asked alone.
	DownloadAddress(s file.State, shared bool) (Address, error)
	// OperatorAddress returns where a completed file is for an operator who
	// looks at it, for ttl from now. No cache keeps it. A browser saves it when
	// attachment is set, and else shows what it can show safely.
	OperatorAddress(s file.State, attachment bool, ttl time.Duration) (Address, error)
	// Has reports whether files can go to a bucket, and be read from it.
	Has(bucket string) bool
	// Start starts a multipart upload of a pending file and returns the
	// storage's name of it.
	Start(ctx context.Context, s file.State) (string, error)
	// Finish assembles the parts of a multipart upload once the storage holds
	// all of them, and fails with file.ErrNotUploaded before. It succeeds when
	// the storage no longer knows the upload, which may be finished: Head
	// tells.
	Finish(ctx context.Context, s file.State) error
	// Abort discards a multipart upload and its parts; there need not be one.
	Abort(ctx context.Context, s file.State) error
	// Head returns what is at the key of a file, or fails with
	// file.ErrNotUploaded.
	Head(ctx context.Context, s file.State) (Object, error)
	// Remove removes what is at the key of a file, if anything.
	Remove(ctx context.Context, s file.State) error
}

// Variants signs the addresses of the variants of images.
type Variants interface {
	// Address returns where the variant v of the image s is, until expires.
	Address(s file.State, v file.Variant, expires time.Time) string
}

// Meter counts what happened.
type Meter interface {
	Created(ctx context.Context, app, purpose string)
	Refused(ctx context.Context, app, reason string)
	Completed(ctx context.Context, s file.State)
	Deleted(ctx context.Context, s file.State, reason file.Reason)
}

// Apps are the apps that crate serves at the moment.
type Apps interface {
	// App returns the rules of an app, also of one that is turned off, whose
	// files are still cleaned up. It fails with file.ErrUnknownApp for one that
	// crate does not have, and with file.ErrAppUnusable while its rules cannot
	// be read.
	App(id string) (App, error)
	// Refresh reads the rules anew if they have changed.
	Refresh(ctx context.Context) error
}

// App is what the use cases know of an app that crate serves.
type App struct {
	// Revision tells these rules from those of before and after.
	Revision int64
	Purposes map[string]file.Purpose
	// Limits bound what each user and machine uploads in a day.
	Limits file.Limits
}

// Caller is who calls: a signed-in user or machine of an app, or the app's
// backend.
type Caller struct {
	App string
	// ID is the user's or the machine's, and empty for the backend.
	ID      string
	Machine bool
	Backend bool
}

// may returns nil when the caller may change the file of key: the backend any
// of its app, and others their own. The key itself says whose it is.
func (c Caller) may(key string) error {
	uploader := file.UploaderOf(key)
	switch {
	case uploader == "":
		return file.Invalid("key", "The key is not one of a file.")
	case c.Backend || uploader == c.ID:
		return nil
	}
	return file.ErrNotYours
}

func (c Caller) reason() file.Reason {
	if c.Backend {
		return file.ByBackend
	}
	return file.ByUploader
}
