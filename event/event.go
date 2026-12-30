// Package event is what crate tells other services: the events it publishes
// to NATS JetStream and posts to an app's webhook endpoint, of files that were
// uploaded and files that were deleted.
//
// It is a module of its own that imports the standard library and dove's
// event envelope alone, so that any service can decode crate's events without
// crate's gRPC contract. The Events of github.com/luminyra/crate/sdk/go give each
// event to a function of its type; Decode and TypeOf decode a body by hand.
package event

import (
	"cmp"
	"time"

	"github.com/luminyra/dove/envelope"
)

// Type says what an event tells of. crate may add types, which a receiver
// acknowledges and ignores. Its Matches and MatchesAny compare it with
// patterns such as "file.*".
type Type = envelope.Type

// The types of event.
const (
	// FileCompleted tells of a file that was uploaded and can be downloaded.
	// Its data is FileCompletedData.
	FileCompleted Type = "file.completed"
	// FileDeleted tells of a file, completed before, that is gone. Its data
	// is FileDeletedData. An upload that was never completed is told of by
	// neither event.
	FileDeleted Type = "file.deleted"
)

// Types lists every type crate sends.
var Types = []Type{FileCompleted, FileDeleted}

// DefaultSubjectPrefix comes before the app and the type in the NATS subject
// of an event, when crate's events.subject_prefix is not set.
const DefaultSubjectPrefix = "crate.events"

// Subject returns the NATS subject that crate publishes the events of type t
// of app on: prefix, the app and the type, joined by dots, such as
// crate.events.<app>.file.completed. An empty prefix means
// DefaultSubjectPrefix.
func Subject(prefix, app string, t Type) string {
	return envelope.Subject(cmp.Or(prefix, DefaultSubjectPrefix), app, t)
}

// Subjects returns the NATS subject filter of every event of app under
// prefix: crate.events.<app>.> by default. An empty app takes every app's.
func Subjects(prefix, app string) string {
	return envelope.Subjects(cmp.Or(prefix, DefaultSubjectPrefix), app)
}

// The headers of an event published to NATS, besides dove's envelope:
// Dove-Id, the event's ID, and Dove-Key, which names the file and orders its
// events.
const (
	// HeaderType holds the event's Type.
	HeaderType = "Crate-Event-Type"
	// HeaderApp holds the ID of the app.
	HeaderApp = "Crate-App-Id"
	// HeaderUploader holds the uploader of the file.
	HeaderUploader = "Crate-Uploader"
)

// Message is the body of an event, whose Data is that of its Type. ID is the
// Dove-Id header of a NATS message, or the webhook-id header of a webhook.
type Message[D any] = envelope.Message[D]

// File is what an event says of a file.
type File struct {
	AppID string `json:"appId"`
	// Key names the file in crate's API.
	Key string `json:"key"`
	// Uploader is the ID of the user or machine that the file belongs to, or
	// "backend" for a file of the app itself. It is the first part of Key.
	Uploader string `json:"uploader"`
	// UserID is the Uploader, under the name that every service's events
	// share, unless the file is the app's own.
	UserID  string `json:"userId,omitempty"`
	Purpose string `json:"purpose"`
	// Name is the file's name, when its uploader gave one.
	Name        string `json:"name,omitempty"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
	// SHA256 is the Base64 SHA-256 that the storage checked, when the
	// uploader gave one.
	SHA256       string    `json:"sha256,omitempty"`
	CompleteTime time.Time `json:"completeTime"`
	// ExpireTime is when crate deletes the file by itself, or zero.
	ExpireTime time.Time `json:"expireTime,omitzero"`
}

// FileCompletedData is a file that was uploaded.
type FileCompletedData struct {
	File
}

// Reason says why a file was deleted. crate may add reasons.
type Reason string

// The reasons of a deletion.
const (
	// ByUploader: the user or machine that it belonged to deleted it.
	ByUploader Reason = "uploader"
	// ByBackend: the app's backend deleted it.
	ByBackend Reason = "backend"
	// ByOperator: someone who operates crate deleted it.
	ByOperator Reason = "operator"
	// Expired: the retention of its purpose ended.
	Expired Reason = "expired"
	// UploaderDeleted: ward deleted the user or machine that it belonged to.
	UploaderDeleted Reason = "uploader_deleted"
)

// FileDeletedData is a file that was deleted. Nobody gets an address of it any
// more; those given out before work until crate has removed it from the
// storage, moments later.
type FileDeletedData struct {
	File
	Reason     Reason    `json:"reason"`
	DeleteTime time.Time `json:"deleteTime"`
}

// ErrMalformed marks a body that is not an event, which no retry can handle:
// a consumer should drop it.
var ErrMalformed = envelope.ErrMalformed

// TypeOf returns the type of the event in body.
func TypeOf(body []byte) (Type, error) { return envelope.TypeOf(body) }

// Decode decodes body, the event whose ID is id, as a Message of D, the data
// of its type.
func Decode[D any](id string, body []byte) (Message[D], error) {
	return envelope.Decode[D](id, body)
}
