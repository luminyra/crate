package file

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

// MaxSize is the largest file that a storage takes, 5 TiB.
const MaxSize = 5 << 40

// Uploaders are who may upload files of a purpose. The app's backend always
// may.
type Uploaders struct{ Users, Machines bool }

// Access says who, besides its uploader and the app's backend, may get the
// address of a file.
type Access string

const (
	// ToApp gives it to every signed-in caller of the app who holds the key.
	ToApp Access = "app"
	// ToBackend gives it to nobody else.
	ToBackend Access = "backend"
)

// Purpose is what an app takes files for. crate knows nothing of what its name
// means.
type Purpose struct {
	Name      string
	Uploaders Uploaders
	Downloads Access
	// Types are the content types taken, with the largest size of each in
	// bytes.
	Types map[string]int64
	// Retention is how long after its completion a file is deleted, or zero.
	Retention time.Duration
	// KeepDeleted keeps the files of an uploader whom ward deleted.
	KeepDeleted bool
	// Variants are the names of the variants of its images.
	Variants []string
}

// HasVariant reports whether files of the content type t have the variant
// name.
func (p Purpose) HasVariant(name, t string) bool {
	return Image(t) && slices.Contains(p.Variants, name)
}

// check returns the canonical form of the content type t if the purpose takes
// a file of it and of size bytes.
func (p Purpose) check(t string, size int64) (string, error) {
	t = strings.ToLower(strings.TrimSpace(t))
	limit := p.Types[t]
	if limit <= 0 || !ValidType(t) || Scriptable(t) {
		return "", ErrTypeNotAllowed
	}
	if size <= 0 {
		return "", Invalid("size", "The size must be positive.")
	}
	if size > min(limit, MaxSize) {
		return "", ErrTooLarge
	}
	return t, nil
}

var contentType = regexp.MustCompile(`^[a-z0-9][a-z0-9!#$&^_.+-]{0,62}/[a-z0-9][a-z0-9!#$&^_.+-]{0,62}$`)

// ValidType reports whether t is a media type in lower case and without
// parameters.
func ValidType(t string) bool { return contentType.MatchString(t) }

// Image reports whether t is a type of images.
func Image(t string) bool { return strings.HasPrefix(t, "image/") }

// Scriptable reports whether a browser that opens a file of the content type t
// may run script in it, or in a part of it. Such files are never taken,
// whatever the configuration.
func Scriptable(t string) bool {
	top, sub, _ := strings.Cut(t, "/")
	switch {
	case top == "multipart" || top == "message":
		return true
	case sub == "xml" || strings.HasSuffix(sub, "+xml") || strings.HasPrefix(sub, "xml-") || strings.HasPrefix(sub, "svg"):
		return true
	case strings.Contains(sub, "html") || strings.Contains(sub, "javascript") || strings.Contains(sub, "ecmascript"):
		return true
	case top == "text" && (sub == "jscript" || sub == "livescript" || sub == "xsl"):
		return true
	}
	return false
}
