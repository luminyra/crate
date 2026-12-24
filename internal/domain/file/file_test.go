package file_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/writ/writtest"
)

const mib = 1 << 20

var (
	at     = time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	rules  = file.Rules{SingleUpTo: 64 * mib, PartSize: 16 * mib, CompleteWithin: 24 * time.Hour}
	photos = file.Purpose{Name: "photo", Types: map[string]int64{"image/png": 100 * mib, "image/svg+xml": mib}, Variants: []string{"thumb"}}
	sum    = "47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU="
)

func spec(edit func(*file.Spec)) file.Spec {
	s := file.Spec{App: "shop", Uploader: "u1", ContentType: "image/png", Size: 3}
	if edit != nil {
		edit(&s)
	}
	return s
}

func TestKeys(t *testing.T) {
	a, b := file.NewKey("machine_1"), file.NewKey("machine_1")
	if a == b || file.UploaderOf(a) != "machine_1" {
		t.Fatal(a, b)
	}
	// 26 characters of base 32 hold 130 bits.
	if _, random, _ := strings.Cut(a, "/"); len(random) < 26 {
		t.Errorf("only %d random characters", len(random))
	}
	for _, k := range []string{"", "u1", "u1/", "/x", "u1/a/b", "../x", "u1/..", "u 1/x", "u1/a%2f", strings.Repeat("u", 129) + "/x", "u/" + strings.Repeat("x", 200)} {
		if file.ValidKey(k) {
			t.Errorf("%q passes", k)
		}
	}
}

func TestNewUpload(t *testing.T) {
	f, err := file.NewUpload(spec(func(s *file.Spec) { s.ContentType, s.SHA256, s.Name = " Image/PNG", sum, "报告.png" }), photos, rules, at)
	if err != nil {
		t.Fatal(err)
	}
	s := f.State()
	if s.ContentType != "image/png" || s.SHA256 != sum || s.Status != file.Pending || s.Multipart() || !s.DueAt().Equal(at.Add(24*time.Hour)) ||
		s.String() != "shop/"+s.Key || file.UploaderOf(s.Key) != "u1" {
		t.Errorf("%+v", s)
	}
	for name, c := range map[string]struct {
		edit func(*file.Spec)
		want error
	}{
		"uploader":       {func(s *file.Spec) { s.Uploader = "a/b" }, file.ErrInvalid},
		"other type":     {func(s *file.Spec) { s.ContentType = "image/gif" }, file.ErrTypeNotAllowed},
		"configured SVG": {func(s *file.Spec) { s.ContentType = "image/svg+xml" }, file.ErrTypeNotAllowed},
		"empty":          {func(s *file.Spec) { s.Size = 0 }, file.ErrInvalid},
		"too large":      {func(s *file.Spec) { s.Size = 100*mib + 1 }, file.ErrTooLarge},
		"short checksum": {func(s *file.Spec) { s.SHA256 = "AAAA" }, file.ErrInvalid},
		"path in name":   {func(s *file.Spec) { s.Name = "../x.png" }, file.ErrInvalid},
		"line in name":   {func(s *file.Spec) { s.Name = "a\r\nb" }, file.ErrInvalid},
		"disguised name": {func(s *file.Spec) { s.Name = "a\u202egnp.exe" }, file.ErrInvalid},
		"name not UTF-8": {func(s *file.Spec) { s.Name = "\xff" }, file.ErrInvalid},
		"name too long":  {func(s *file.Spec) { s.Name = strings.Repeat("x", 256) }, file.ErrInvalid},
	} {
		if _, err := file.NewUpload(spec(c.edit), photos, rules, at); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestParts(t *testing.T) {
	f, err := file.NewUpload(spec(func(s *file.Spec) { s.Size, s.SHA256 = 65*mib, sum }), photos, rules, at)
	if err != nil {
		t.Fatal(err)
	}
	s := f.State()
	if count, size := s.Parts(); !s.Multipart() || count != 5 || size != 16*mib || s.SHA256 != "" {
		t.Errorf("%d parts of %d, checksum %q", count, size, s.SHA256)
	}
	var total int64
	for n := 1; n <= 5; n++ {
		p, ok := s.Part(n)
		if !ok || p.Offset != total {
			t.Fatal(n, p, ok)
		}
		total += p.Size
	}
	if total != s.Size {
		t.Errorf("the parts hold %d of %d bytes", total, s.Size)
	}
	for _, n := range []int{0, 6} {
		if _, ok := s.Part(n); ok {
			t.Errorf("part %d", n)
		}
	}
	// No file needs more parts than a storage takes.
	for _, size := range []int64{160_000 * mib, 160_000*mib + 1, file.MaxSize} {
		c := file.Cut(size, 64*mib, 16*mib)
		if c.Count > file.MaxParts || c.Size > file.MaxPartSize || int64(c.Count)*c.Size < size {
			t.Errorf("%d bytes: %+v", size, c)
		}
	}
	if c := file.Cut(64*mib, 64*mib, 16*mib); c.Count != 1 {
		t.Errorf("at the limit: %+v", c)
	}
}

func TestLife(t *testing.T) {
	upload := func() *file.File {
		f, err := file.NewUpload(spec(nil), photos, rules, at)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	f := upload()
	if done, err := f.Complete(time.Hour, at); !done || err != nil || !f.State().DueAt().Equal(at.Add(time.Hour)) {
		t.Fatal(done, err, f.State())
	}
	if done, err := f.Complete(time.Hour, at); done || err != nil {
		t.Error("completed twice", done, err)
	}
	if err := f.Start("id"); !errors.Is(err, file.ErrCompleted) {
		t.Error(err)
	}
	if _, changed := f.Expire(at.Add(time.Hour - 1)); changed {
		t.Error("expired early")
	}
	if held, changed := f.Expire(at.Add(time.Hour)); !held || !changed {
		t.Error("not expired")
	}
	if _, changed := f.Delete(file.ByUploader, at); changed {
		t.Error("deleted twice")
	}
	if _, err := f.Complete(0, at); !errors.Is(err, file.ErrNotFound) {
		t.Error(err)
	}
	events := f.PullEvents()
	writtest.AssertNames(t, events, file.EventCompleted, file.EventRemoved)
	if r, _ := writtest.Find[*file.Removed](events); r.Reason != file.Expired || r.ID == "" || r.File.Key != f.State().Key {
		t.Errorf("%+v", r)
	}

	// An upload never completed goes without a word.
	p := upload()
	if held, changed := p.Expire(at.Add(24 * time.Hour)); held || !changed || len(p.PullEvents()) != 0 {
		t.Error("an abandoned upload", held, changed)
	}
	// A completed file without a retention stays.
	k := upload()
	if _, err := k.Complete(0, at); err != nil || !k.State().DueAt().IsZero() {
		t.Error(err, k.State().DueAt())
	}
	if _, changed := k.Expire(at.AddDate(50, 0, 0)); changed {
		t.Error("a file without a retention expired")
	}
}

func TestRefusal(t *testing.T) {
	for _, err := range []error{file.ErrNotFound, file.Invalid("key", "x"), fmt.Errorf("load: %w", file.ErrNotYours)} {
		if !file.Refusal(err) {
			t.Errorf("%v is a fault", err)
		}
	}
	for _, err := range []error{nil, errors.New("x"), file.ErrUnavailable, fmt.Errorf("%w: %w", file.ErrUnavailable, errors.New("503"))} {
		if file.Refusal(err) {
			t.Errorf("%v is a refusal", err)
		}
	}
}

func TestTypes(t *testing.T) {
	for _, bad := range []string{"image/svg+xml", "text/html", "application/xhtml+xml", "text/xml", "application/xml", "text/javascript", "application/ecmascript", "multipart/related", "message/rfc822", "text/xsl"} {
		if !file.Scriptable(bad) {
			t.Errorf("%s is taken", bad)
		}
	}
	for _, good := range []string{"image/png", "application/pdf", "text/plain", "video/mp4", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"} {
		if file.Scriptable(good) || !file.ValidType(good) {
			t.Errorf("%s is refused", good)
		}
	}
	if file.ValidType("image/png; q=1") || file.ValidType("IMAGE/png") || file.ValidType("image") {
		t.Error("a malformed type passes")
	}
	if !photos.HasVariant("thumb", "image/png") || photos.HasVariant("thumb", "application/pdf") || photos.HasVariant("large", "image/png") {
		t.Error("variants")
	}
}
