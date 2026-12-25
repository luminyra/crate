// Package file is crate's domain: the files that an app's users, machines and
// backends upload to the storage, what each purpose of an app takes, and how a
// file moves from an allowed upload to a completed file to a deleted one.
package file

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/luminyra/writ"
)

// Slack is how long after the address of an upload expired a request that
// began in time may still store the file.
const Slack = time.Hour

// MaxName is the longest name of a file, in bytes.
const MaxName = 255

// Status says where a file stands.
type Status string

// The statuses of a file, which only moves forward: from pending to ready to
// deleted, or from pending to deleted.
const (
	// Pending: the upload was allowed, and the file may be there.
	Pending Status = "pending"
	// Ready: the file is there, and can be downloaded.
	Ready Status = "ready"
	// Deleted: the file is gone for everybody, and may still have to be
	// removed from the storage.
	Deleted Status = "deleted"
)

// ID names a file: its app, and its key within the app.
type ID struct{ App, Key string }

// String is the name of the file in the storage, whose first segment is the
// app.
func (id ID) String() string { return id.App + "/" + id.Key }

// State is a file, as a repository stores it.
type State struct {
	ID
	Uploader    string
	Purpose     string
	Name        string
	ContentType string
	Size        int64
	// SHA256 is the Base64 SHA-256 that the storage checks, or empty.
	SHA256 string
	Status Status
	// PartSize is the size of each part but the last of a multipart upload,
	// and zero for a file sent with one request. UploadID is the storage's
	// name of the multipart upload, once it was started.
	PartSize int64
	UploadID string
	// Bucket is that of the storage which holds the file. It stays the same
	// when its purpose moves to another one.
	Bucket string

	CreatedAt time.Time
	// UploadUntil is when the upload can be completed no more; no address of
	// it works longer.
	UploadUntil time.Time
	// CompletedAt, ExpiresAt and DeletedAt are zero until, or unless, they
	// apply.
	CompletedAt, ExpiresAt, DeletedAt time.Time
}

// Multipart reports whether the file is sent as a multipart upload.
func (s State) Multipart() bool { return s.PartSize > 0 }

// DueAt returns when the clean-up has to look at the file: at a pending one
// when its time to complete has passed, at a completed one when it expires,
// and at a deleted one from its deletion. The zero time is never.
func (s State) DueAt() time.Time {
	switch s.Status {
	case Pending:
		return s.UploadUntil
	case Ready:
		return s.ExpiresAt
	}
	return s.DeletedAt
}

// SettledAt returns when nothing can be uploaded at the key any more, so that a
// file removed from then on stays removed.
func (s State) SettledAt() time.Time { return s.UploadUntil.Add(Slack) }

// File is the aggregate of a file. It holds what was announced of it; the
// file itself never passes crate.
type File struct {
	writ.Root
	s State
}

// Spec is what an uploader announces of a file.
type Spec struct {
	App, Uploader string
	Name          string
	ContentType   string
	Size          int64
	// SHA256 is optional, in Base64.
	SHA256 string
}

// Rules are how uploads are cut and how long they may take.
type Rules struct {
	// SingleUpTo is the largest file sent with one request.
	SingleUpTo int64
	// PartSize is the size of the parts of a larger one.
	PartSize int64
	// CompleteWithin is how long an upload may stay incomplete.
	CompleteWithin time.Duration
}

// NewUpload returns the pending file of an upload that p takes.
func NewUpload(spec Spec, p Purpose, r Rules, now time.Time) (*File, error) {
	if p.Closed {
		return nil, ErrPurposeClosed
	}
	if !ValidUploader(spec.Uploader) {
		return nil, Invalid("uploader", "The uploader must be an ID of up to 128 letters, digits and ._-.")
	}
	contentType, err := p.check(spec.ContentType, spec.Size)
	if err != nil {
		return nil, err
	}
	if !validName(spec.Name) {
		return nil, Invalid("name", "The name must be up to 255 bytes of UTF-8 without slashes and control characters.")
	}
	if spec.SHA256 != "" {
		sum, err := base64.StdEncoding.Strict().DecodeString(spec.SHA256)
		if err != nil || len(sum) != sha256.Size {
			return nil, Invalid("sha256", "The checksum must be the 32 bytes of a SHA-256 in Base64.")
		}
	}
	s := State{
		App: spec.App, Key: NewKey(spec.Uploader), Uploader: spec.Uploader, Purpose: p.Name, Name: spec.Name,
		ContentType: contentType, Size: spec.Size, SHA256: spec.SHA256,
		Status: Pending, Bucket: p.Bucket, CreatedAt: now, UploadUntil: now.Add(r.CompleteWithin),
	}
	if parts := Cut(spec.Size, r.SingleUpTo, r.PartSize); parts.Count > 1 {
		// A storage does not check the SHA-256 of a file sent in parts, so
		// crate does not claim one.
		s.PartSize, s.SHA256 = parts.Size, ""
	}
	return &File{Root: writ.NewRoot(s.String()), s: s}, nil
}

func validName(name string) bool {
	return len(name) <= MaxName && utf8.ValidString(name) && !strings.ContainsFunc(name, func(r rune) bool {
		// Format characters could disguise the extension.
		return r == '/' || r == '\\' || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) && r != '\u200d'
	})
}

// Restore returns the file that a repository read at version.
func Restore(s State, version int64) *File {
	return &File{Root: writ.LoadRoot(s.String(), version), s: s}
}

// State returns the file.
func (f *File) State() State { return f.s }

// Start records the storage's name of the multipart upload of a pending file.
func (f *File) Start(uploadID string) error {
	if err := f.Uploadable(); err != nil {
		return err
	}
	f.s.UploadID = uploadID
	return nil
}

// Uploadable returns nil while parts of the file may be sent.
func (f *File) Uploadable() error {
	switch f.s.Status {
	case Pending:
		return nil
	case Ready:
		return ErrCompleted
	}
	return ErrNotFound
}

// Matches reports whether a file of contentType and size is the one that was
// announced.
func (s State) Matches(contentType string, size int64) bool {
	return size == s.Size && strings.EqualFold(contentType, s.ContentType)
}

// Complete makes a pending file ready, now that the storage holds it, to
// expire after retention unless that is zero. It reports false when it
// already was ready, and fails with ErrNotFound for one that is deleted.
func (f *File) Complete(retention time.Duration, now time.Time) (bool, error) {
	switch f.s.Status {
	case Ready:
		return false, nil
	case Deleted:
		return false, ErrNotFound
	}
	f.s.Status, f.s.CompletedAt = Ready, now
	if retention > 0 {
		f.s.ExpiresAt = now.Add(retention)
	}
	f.Record(&Completed{Name: EventCompleted, At: now, ID: newEventID(), File: f.s})
	return true, nil
}

// Delete deletes the file for reason. It reports whether it was ready before,
// and so counted as held, and whether it changed.
func (f *File) Delete(reason Reason, now time.Time) (held, changed bool) {
	if f.s.Status == Deleted {
		return false, false
	}
	held = f.s.Status == Ready
	f.s.Status, f.s.DeletedAt = Deleted, now
	if held {
		// Nobody was told of an upload that was never completed.
		f.Record(&Removed{Name: EventRemoved, At: now, ID: newEventID(), File: f.s, Reason: reason})
	}
	return held, true
}

// Expire deletes the file if it was not completed in time or its retention
// has ended, and reports as Delete does.
func (f *File) Expire(now time.Time) (held, changed bool) {
	due := f.s.DueAt()
	if f.s.Status == Deleted || due.IsZero() || now.Before(due) {
		return false, false
	}
	return f.Delete(Expired, now)
}
