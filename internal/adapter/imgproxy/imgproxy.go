// Package imgproxy signs the addresses of variants of images that an imgproxy
// (https://imgproxy.net) makes of the files in the bucket. A variant is one
// that the configuration names: clients never choose how an image is
// transformed.
package imgproxy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/veto"
)

// MaxSide is the largest width or height of a variant, in pixels.
const MaxSide = 8192

// MinSecret is the fewest bytes of a key or a salt.
const MinSecret = 16

// Config locates an imgproxy that reads the bucket.
type Config struct {
	// URL is where clients reach it. Empty turns variants off.
	URL string `toml:"url" env:"URL"`
	// Key and Salt sign its URLs: its IMGPROXY_KEY and IMGPROXY_SALT, in hex.
	Key  string `toml:"key" env:"KEY" secret:"true"`
	Salt string `toml:"salt" env:"SALT" secret:"true"`
}

// Enabled reports whether an imgproxy is configured.
func (c Config) Enabled() bool { return c.URL != "" }

// Validate reports every malformed setting.
func (c Config) Validate() error {
	var p veto.Collector
	if !c.Enabled() {
		if c.Key != "" || c.Salt != "" {
			p.Addf("url", "must name the imgproxy that key and salt belong to")
		}
		return p.Err()
	}
	if u, err := url.Parse(c.URL); err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		p.Addf("url", "must be an http or https URL")
	}
	for name, s := range map[string]string{"key": c.Key, "salt": c.Salt} {
		if b, err := hex.DecodeString(s); err != nil || len(b) < MinSecret {
			p.Addf(name, "must be hex of at least %d bytes, as in imgproxy", MinSecret)
		}
	}
	return p.Err()
}

// Variant says how a variant is made of an image.
type Variant struct {
	// Resize is fit, which keeps the whole image within Width and Height, or
	// fill, which covers them and cuts off the rest around the center. An
	// image is never enlarged.
	Resize string `toml:"resize"`
	// Width and Height are in pixels. For fit, one of them may be zero.
	Width  int `toml:"width"`
	Height int `toml:"height"`
	// Format is webp, avif, jpg or png.
	Format string `toml:"format"`
	// Quality is 1 to 100, or zero for imgproxy's own.
	Quality int `toml:"quality"`
}

// Validate reports every malformed setting.
func (v Variant) Validate() error {
	var p veto.Collector
	if v.Width < 0 || v.Width > MaxSide {
		p.Addf("width", "must be 0 to %d", MaxSide)
	}
	if v.Height < 0 || v.Height > MaxSide {
		p.Addf("height", "must be 0 to %d", MaxSide)
	}
	switch v.Resize {
	case "fit":
		if v.Width == 0 && v.Height == 0 {
			p.Addf("width", "must be set, or height")
		}
	case "fill":
		if v.Width == 0 || v.Height == 0 {
			p.Addf("width", "must be set, and height, to fill them")
		}
	default:
		p.Addf("resize", "must be fit or fill")
	}
	switch v.Format {
	case "webp", "avif", "jpg", "png":
	default:
		p.Addf("format", "must be webp, avif, jpg or png")
	}
	if v.Quality < 0 || v.Quality > 100 {
		p.Addf("quality", "must be 1 to 100, or 0 for imgproxy's own")
	}
	return p.Err()
}

// options returns the processing options of v. Metadata, such as where a photo
// was taken, is always left out.
func (v Variant) options() string {
	o := "/rs:" + v.Resize + ":" + strconv.Itoa(v.Width) + ":" + strconv.Itoa(v.Height)
	if v.Quality > 0 {
		o += "/q:" + strconv.Itoa(v.Quality)
	}
	return o + "/sm:1"
}

// Name identifies a variant of a purpose of an app.
type Name struct{ App, Purpose, Variant string }

// Signer signs the addresses of variants.
type Signer struct {
	base      string
	key, salt []byte
	bucket    string
	variants  map[Name]Variant
}

var _ files.Variants = (*Signer)(nil)

// New returns a signer of variants of the images in bucket, for the imgproxy of
// cfg.
func New(cfg Config, bucket string, variants map[Name]Variant) (*Signer, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(cfg.Key)
	if err != nil {
		return nil, fmt.Errorf("key: %w", err)
	}
	salt, err := hex.DecodeString(cfg.Salt)
	if err != nil {
		return nil, fmt.Errorf("salt: %w", err)
	}
	return &Signer{base: strings.TrimSuffix(cfg.URL, "/"), key: key, salt: salt, bucket: bucket, variants: variants}, nil
}

// Address returns where the variant name of the image st is, until expires.
// imgproxy reads the image from s3://<bucket>/<app>/<key>.
func (s *Signer) Address(st file.State, name string, expires time.Time) string {
	v := s.variants[Name{st.App, st.Purpose, name}]
	source := base64.RawURLEncoding.EncodeToString([]byte("s3://" + s.bucket + "/" + st.String()))
	path := v.options() + "/exp:" + strconv.FormatInt(expires.Unix(), 10) + "/" + source + "." + v.Format
	return s.base + "/" + s.sign(path) + path
}

// sign returns the signature of path, as
// https://docs.imgproxy.net/usage/signing_url describes.
func (s *Signer) sign(path string) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write(s.salt)
	mac.Write([]byte(path))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
