package file

import (
	"maps"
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
	// Variants are the smaller versions that there are of its images.
	Variants []Variant
	// Bucket is where its files go from now on.
	Bucket string
	// Closed says that it takes no more uploads. Its files stay as they are.
	Closed bool
}

// Variant returns the variant called name of files of the content type t.
func (p Purpose) Variant(name, t string) (Variant, bool) {
	i := slices.IndexFunc(p.Variants, func(v Variant) bool { return v.Name == name })
	if i < 0 || !Image(t) {
		return Variant{}, false
	}
	return p.Variants[i], true
}

// ValidTerm reports whether s can name a purpose or a variant.
func ValidTerm(s string) bool { return len(s) <= maxTerm && Plain(s) }

// Validate reports the first thing wrong with the purpose, as an error about
// purposes.
func (p Purpose) Validate() error {
	wrong := func(message string) error { return Invalid("purposes", "The purpose "+p.Name+": "+message) }
	if !ValidTerm(p.Name) {
		return Invalid("purposes", "A purpose's name must be up to 64 letters, digits and ._-.")
	}
	if p.Downloads != ToApp && p.Downloads != ToBackend {
		return wrong("Say who may download its files: the app, or its backend alone.")
	}
	if len(p.Types) == 0 {
		return wrong("List at least one content type and its largest size.")
	}
	images := false
	for _, t := range slices.Sorted(maps.Keys(p.Types)) {
		switch size := p.Types[t]; {
		case !ValidType(t):
			return wrong("A content type is in lower case and without parameters, such as image/png.")
		case Scriptable(t):
			return wrong(t + " is never taken: such files can run script in a browser.")
		case size < 1 || size > MaxSize:
			return wrong("The largest size of " + t + " must be 1 byte to 5 TiB.")
		}
		images = images || Image(t)
	}
	if p.Retention < 0 || p.Retention%time.Second != 0 {
		return wrong("The retention must be whole seconds, or none.")
	}
	if len(p.Variants) > 0 && !images {
		return wrong("Variants need a type of images.")
	}
	if len(p.Variants) > MaxVariants {
		return wrong("It may have up to 10 variants.")
	}
	for i, v := range p.Variants {
		if problem := v.problem(); problem != "" {
			return wrong(problem)
		}
		if slices.ContainsFunc(p.Variants[:i], func(x Variant) bool { return x.Name == v.Name }) {
			return wrong("The variant " + v.Name + " is listed twice.")
		}
	}
	return nil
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
