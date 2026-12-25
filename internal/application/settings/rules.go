package settings

import (
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/luminyra/crate/internal/domain/file"
)

// maxPurposes bounds the purposes of an app.
const maxPurposes = 50

// DefaultLimits are those of an app that was just added.
var DefaultLimits = file.Limits{Uploads: 300, Bytes: 1 << 30}

// Rules are how crate serves an app.
type Rules struct {
	// Purposes are what the app takes files for. One without a Bucket uses the
	// default one of crate's configuration.
	Purposes []file.Purpose
	// Limits bound what each user and machine uploads in a day.
	Limits file.Limits
}

func (r Rules) purpose(name string) (file.Purpose, bool) {
	i := slices.IndexFunc(r.Purposes, func(p file.Purpose) bool { return p.Name == name })
	if i < 0 {
		return file.Purpose{}, false
	}
	return r.Purposes[i], true
}

// Checked returns r as it was stored, or an error matching ErrUnreadable when it
// cannot be used.
func (r Rules) Checked() (Rules, error) {
	if err := r.Validate(); err != nil {
		return Rules{}, fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	return r, nil
}

// Validate reports the first thing wrong with the rules by themselves.
func (r Rules) Validate() error {
	if len(r.Purposes) > maxPurposes {
		return file.Invalid("purposes", "An app may have up to 50 purposes.")
	}
	open := false
	for i, p := range r.Purposes {
		if err := p.Validate(); err != nil {
			return err
		}
		if slices.ContainsFunc(r.Purposes[:i], func(x file.Purpose) bool { return x.Name == p.Name }) {
			return file.Invalid("purposes", "The purpose "+p.Name+" is listed twice.")
		}
		open = open || p.Uploaders.Users || p.Uploaders.Machines
	}
	if r.Limits.Uploads < 0 || r.Limits.Bytes < 0 || open && (r.Limits.Uploads == 0 || r.Limits.Bytes == 0) {
		return file.Invalid("limits", "Say how many files and bytes each user and machine may upload in a day. Both must be positive.")
	}
	return nil
}

// differing returns the names of the settings in which r is not as old, such as
// purposes.avatar.
func (r Rules) differing(old Rules) []string {
	var out []string
	names := map[string]bool{}
	for _, p := range slices.Concat(old.Purposes, r.Purposes) {
		names[p.Name] = true
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		a, had := old.purpose(name)
		b, has := r.purpose(name)
		if had != has || !same(a, b) {
			out = append(out, "purposes."+name)
		}
	}
	if len(out) == 0 && !slices.EqualFunc(old.Purposes, r.Purposes, func(a, b file.Purpose) bool { return a.Name == b.Name }) {
		out = append(out, "purposes") // in another order.
	}
	if r.Limits != old.Limits {
		out = append(out, "limits")
	}
	return out
}

// same compares two purposes, whose variants have no order.
func same(a, b file.Purpose) bool {
	byName := func(list []file.Variant) []file.Variant {
		return slices.SortedFunc(slices.Values(list), func(a, b file.Variant) int { return cmp.Compare(a.Name, b.Name) })
	}
	if !slices.Equal(byName(a.Variants), byName(b.Variants)) || !maps.Equal(a.Types, b.Types) {
		return false
	}
	a.Variants, b.Variants, a.Types, b.Types = nil, nil, nil, nil
	return reflect.DeepEqual(a, b)
}
