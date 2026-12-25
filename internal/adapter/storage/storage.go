// Package storage is crate's object storage: buckets of an S3-compatible
// service, such as Amazon S3, Cloudflare R2, SeaweedFS or RustFS, with
// github.com/luminyra/silo. The file of an app is at <app>/<key> of the bucket
// that it was uploaded to. Uploads and
// downloads go to the storage directly, at the addresses that this package
// signs.
package storage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/silo"
)

// finishTimeout bounds the assembling of a multipart upload, which a storage
// may take minutes for.
const finishTimeout = 5 * time.Minute

// Config sets up the storage.
type Config struct {
	silo.Config
	// Buckets are more buckets than Bucket, with the same credentials.
	Buckets []string
	// PublicEndpoint is where clients reach the storage, when it is not
	// Endpoint: the addresses are signed for it.
	PublicEndpoint string
	// Timeout bounds each request that crate itself sends.
	Timeout time.Duration
	// Lifetime is how long the address of a download works at least.
	Lifetime time.Duration
	// Window is how long a file keeps the same address.
	Window time.Duration
}

// Storage signs the addresses of uploads and downloads, and assembles, looks
// at and removes files.
type Storage struct {
	buckets       map[string]bucket
	timeout       time.Duration
	ttl, lifetime time.Duration
}

// bucket is a client of one bucket.
type bucket struct {
	client *silo.Client
	// uploads signs for the public endpoint, also what operators read, and downloads does so at the
	// start of the current window, so that every address of a file is the same
	// within it. They send no requests.
	uploads, downloads *silo.Client
}

var _ files.Storage = (*Storage)(nil)

// New returns the storage of cfg.
func New(cfg Config) (*Storage, error) {
	s := &Storage{buckets: map[string]bucket{}, timeout: cfg.Timeout, ttl: cfg.Lifetime + cfg.Window, lifetime: cfg.Lifetime}
	for _, name := range append([]string{cfg.Bucket}, cfg.Buckets...) {
		one := cfg
		one.Bucket = name
		b, err := open(one)
		if err != nil {
			return nil, err
		}
		s.buckets[name] = b
	}
	return s, nil
}

func open(cfg Config) (bucket, error) {
	client, err := silo.New(cfg.Config)
	if err != nil {
		return bucket{}, err
	}
	public := cfg.Config
	if cfg.PublicEndpoint != "" {
		public.Endpoint = cfg.PublicEndpoint
	}
	uploads, err := silo.New(public)
	if err != nil {
		return bucket{}, fmt.Errorf("public_endpoint: %w", err)
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	public.Now = func() time.Time { return now().UTC().Truncate(cfg.Window) }
	downloads, err := silo.New(public)
	return bucket{client: client, uploads: uploads, downloads: downloads}, err
}

// Has implements files.Storage.
func (s *Storage) Has(name string) bool {
	_, ok := s.buckets[name]
	return ok
}

// of returns the bucket of a file. It fails for one that the configuration does
// not list any more, whose files are out of reach until it does again.
func (s *Storage) of(st file.State) (bucket, error) {
	b, ok := s.buckets[st.Bucket]
	if !ok {
		return bucket{}, fmt.Errorf("%w: the bucket %q of the file is not in the configuration", file.ErrUnavailable, st.Bucket)
	}
	return b, nil
}

// PartAddress signs a PUT of exactly the size of p, which the storage then
// enforces, and for a file sent with one request, of its type and checksum.
func (s *Storage) PartAddress(st file.State, p file.Part, ttl time.Duration) (files.Address, error) {
	b, err := s.of(st)
	if err != nil {
		return files.Address{}, err
	}
	if st.Multipart() {
		a, err := b.uploads.Upload(st.String(), st.UploadID).PresignPart(p.Number, p.Size, ttl)
		return address(a), err
	}
	a, err := b.uploads.PresignPut(st.String(), p.Size, ttl, silo.PutOptions{ContentType: st.ContentType, ChecksumSHA256: st.SHA256})
	return address(a), err
}

// DownloadAddress signs a GET whose response has the type of the file, whatever
// the storage recorded, and is shown by a browser only when it is an image, a
// sound or a video; a browser saves anything else.
func (s *Storage) DownloadAddress(st file.State, shared bool) (files.Address, error) {
	scope := "private"
	if shared {
		scope = "public"
	}
	b, err := s.of(st)
	if err != nil {
		return files.Address{}, err
	}
	a, err := b.downloads.PresignGet(st.String(), s.ttl, silo.ResponseHeaders{
		ContentType: st.ContentType, ContentDisposition: disposition(st, media(st)),
		CacheControl: fmt.Sprintf("%s, max-age=%d, immutable", scope, int64(s.lifetime/time.Second)),
	})
	return address(a), err
}

// media reports whether st is an image, a sound or a video.
func media(st file.State) bool {
	top, _, _ := strings.Cut(st.ContentType, "/")
	return top == "image" || top == "audio" || top == "video"
}

// disposition has a browser show st, or save it under its name if it has one.
func disposition(st file.State, inline bool) string {
	d := "attachment"
	if st.Name != "" {
		d = silo.Attachment(st.Name)
	}
	if inline {
		d = "inline" + strings.TrimPrefix(d, "attachment")
	}
	return d
}

// OperatorAddress signs a GET that works for ttl from now, whatever the window.
// A browser shows PDFs too, in a viewer that keeps them apart from the page.
func (s *Storage) OperatorAddress(st file.State, attachment bool, ttl time.Duration) (files.Address, error) {
	inline := !attachment && (media(st) || st.ContentType == "application/pdf")
	b, err := s.of(st)
	if err != nil {
		return files.Address{}, err
	}
	a, err := b.uploads.PresignGet(st.String(), ttl, silo.ResponseHeaders{
		ContentType: st.ContentType, ContentDisposition: disposition(st, inline), CacheControl: "private, no-store",
	})
	return address(a), err
}

func address(p silo.Presigned) files.Address {
	return files.Address{Method: p.Method, URL: p.URL, Headers: p.Header, ExpiresAt: p.Expires}
}

// Start starts a multipart upload.
func (s *Storage) Start(ctx context.Context, st file.State) (string, error) {
	b, err := s.of(st)
	if err != nil {
		return "", err
	}
	call, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	u, err := b.client.CreateUpload(call, st.String(), silo.PutOptions{ContentType: st.ContentType})
	if err != nil {
		return "", unavailable(ctx, err)
	}
	return u.ID, nil
}

// Finish assembles the parts that the storage lists, once they are exactly
// those that the file was cut into.
func (s *Storage) Finish(ctx context.Context, st file.State) error {
	b, err := s.of(st)
	if err != nil {
		return err
	}
	call, cancel := context.WithTimeout(ctx, finishTimeout)
	defer cancel()
	u := b.client.Upload(st.String(), st.UploadID)
	parts, err := u.Parts(call)
	if errors.Is(err, silo.ErrNotFound) {
		return nil
	}
	if err != nil {
		return unavailable(ctx, err)
	}
	if count, _ := st.Parts(); len(parts) != count {
		return file.ErrNotUploaded
	}
	for i, p := range parts {
		if want, ok := st.Part(i + 1); !ok || p.Number != want.Number || p.Size != want.Size {
			return file.ErrNotUploaded
		}
	}
	if _, err := u.Complete(call, parts); err != nil && !errors.Is(err, silo.ErrNotFound) {
		return unavailable(ctx, err)
	}
	return nil
}

// Abort discards a multipart upload.
func (s *Storage) Abort(ctx context.Context, st file.State) error {
	b, err := s.of(st)
	if err != nil {
		return err
	}
	call, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	if err := b.client.Upload(st.String(), st.UploadID).Abort(call); err != nil && !errors.Is(err, silo.ErrNotFound) {
		return unavailable(ctx, err)
	}
	return nil
}

// Head returns what is at the key of a file.
func (s *Storage) Head(ctx context.Context, st file.State) (files.Object, error) {
	b, err := s.of(st)
	if err != nil {
		return files.Object{}, err
	}
	call, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	info, err := b.client.Head(call, st.String())
	if errors.Is(err, silo.ErrNotFound) {
		return files.Object{}, file.ErrNotUploaded
	}
	if err != nil {
		return files.Object{}, unavailable(ctx, err)
	}
	return files.Object{ContentType: info.ContentType, Size: info.Size}, nil
}

// Remove removes what is at the key of a file.
func (s *Storage) Remove(ctx context.Context, st file.State) error {
	b, err := s.of(st)
	if err != nil {
		return err
	}
	call, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	if err := b.client.Delete(call, st.String()); err != nil {
		return unavailable(ctx, err)
	}
	return nil
}

// unavailable tells a failure of the storage from the end of the call.
func unavailable(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return err
	}
	return fmt.Errorf("%w: %w", file.ErrUnavailable, err)
}
