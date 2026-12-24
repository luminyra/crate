package file

import (
	"crypto/rand"
	"strings"
)

const (
	// Backend is the uploader of the files that belong to an app itself. No
	// user or machine of ward has this ID.
	Backend = "backend"
	// MaxUploader is the longest ID of an uploader, in bytes.
	MaxUploader = 128
	// MaxKey is the longest key, in bytes.
	MaxKey = MaxUploader + 64
)

// NewKey returns a new key of uploader, <uploader>/<random>, whose random part
// holds at least 128 bits and so cannot be guessed.
func NewKey(uploader string) string { return uploader + "/" + rand.Text() }

// UploaderOf returns the uploader that key names, or "" for a key that does
// not look like one that NewKey made.
func UploaderOf(key string) string {
	uploader, random, ok := strings.Cut(key, "/")
	if !ok || len(key) > MaxKey || !ValidUploader(uploader) || !Plain(random) {
		return ""
	}
	return uploader
}

// ValidKey reports whether key looks like one that NewKey made.
func ValidKey(key string) bool { return UploaderOf(key) != "" }

// ValidUploader reports whether id can own files.
func ValidUploader(id string) bool { return len(id) <= MaxUploader && Plain(id) }

// Plain reports whether s is made of letters, digits, -, _ and . alone, and
// is not empty or a relative path segment, so that it is the same in the path
// of a URL.
func Plain(s string) bool {
	for _, c := range []byte(s) {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' && c != '_' && c != '.' {
			return false
		}
	}
	return s != "" && s != "." && s != ".."
}
