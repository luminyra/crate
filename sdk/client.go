package crate

import (
	"context"
	"errors"
	"iter"
	"net/http"
	"strings"

	cratev1 "github.com/luminyra/crate/api/gen/go/crate/v1"
	"github.com/luminyra/trans/rpc"
	"google.golang.org/grpc"
)

// keyPrefix starts every key of an app's backends.
const keyPrefix = "crate_sk_"

// Backend is the uploader of the files that belong to the app itself.
const Backend = "backend"

// ErrNoFile reports a key that names no completed file of the app.
var ErrNoFile = errors.New("crate: no such file")

// ErrUnavailable reports a file whose storage is out of reach for now.
var ErrUnavailable = errors.New("crate: the storage of the file is out of reach")

// ClientConfig says how a backend reaches crate.
type ClientConfig struct {
	// Address is crate's gRPC address: host:port, or disc:///crate with a discoverer.
	Address string `toml:"address" json:"address" env:"ADDRESS" required:"true" usage:"crate's gRPC address, host:port or disc:///crate"`
	// Key is one of the app's crate_sk_ keys in crate's configuration.
	Key string `toml:"key" json:"key" env:"KEY" secret:"true" required:"true" usage:"the app's crate_sk_ key"`
	// Insecure connects without TLS, inside a private network only: the key
	// is sent in the clear.
	Insecure bool `toml:"insecure" json:"insecure" env:"INSECURE" usage:"connect without TLS, inside a private network only"`
}

// Client calls crate as the backend of one app. It is safe for concurrent use.
type Client struct {
	conn *grpc.ClientConn
	// Files is the API itself, for what the methods of Client leave out, such
	// as an upload whose parts a browser sends.
	Files cratev1.BackendServiceClient
	// Storage sends files to the storage. Nil means http.DefaultClient. Set it
	// before the first Upload; one with a Timeout cuts large files short.
	Storage *http.Client
}

// Dial returns a client of the crate that cfg names. It connects when first
// used. opts add to the connection, such as interceptors. Statuses come back
// as crate returned them.
func Dial(cfg ClientConfig, opts ...grpc.DialOption) (*Client, error) {
	return Connect(cfg, rpc.ClientOptions{DialOptions: opts, TrustStatus: true})
}

// Connect returns a client of the crate that cfg names over a connection that
// github.com/luminyra/trans/rpc dials with opts. It connects when first used.
// cfg.Address may be disc:///crate when opts.Discoverer can resolve it, and
// opts carry the interceptors and stats handlers of the calls, such as those
// that github.com/luminyra/obs/oteltrans.Client returns. The calls use TLS,
// from opts.TLS when it is set, unless cfg.Insecure.
func Connect(cfg ClientConfig, opts rpc.ClientOptions) (*Client, error) {
	if cfg.Address == "" {
		return nil, errors.New("crate: Address is required")
	}
	if !strings.HasPrefix(cfg.Key, keyPrefix) {
		return nil, errors.New("crate: Key must be one of the app's keys, starting with " + keyPrefix)
	}
	conn, err := rpc.DialTLS(cfg.Address, cfg.Insecure, opts)
	if err != nil {
		return nil, err
	}
	// The key replaces an authorization that a context carries, such as a
	// user's token.
	return &Client{conn: conn, Files: cratev1.NewBackendServiceClient(rpc.WithKey(conn, cfg.Key))}, nil
}

// Close closes the connection.
func (c *Client) Close() error { return c.conn.Close() }

// File returns a file of the app, pending or completed.
func (c *Client) File(ctx context.Context, key string) (*cratev1.File, error) {
	return c.Files.GetFile(ctx, &cratev1.GetFileRequest{Key: key})
}

// DownloadURLs returns where the completed files among keys are, in the order
// of the keys, for the backend to give to whom it likes: anyone who holds such
// an address can read the file until it expires. variants name variants of
// images to return as well. It takes at most 100 keys. A file that is out of
// reach for now is left out as one that is not there is; the UnavailableKeys of
// Files.GetDownloadURLs tell them apart.
func (c *Client) DownloadURLs(ctx context.Context, keys []string, variants ...string) ([]*cratev1.Download, error) {
	resp, err := c.Files.GetDownloadURLs(ctx, &cratev1.GetDownloadURLsRequest{Keys: keys, Variants: variants})
	return resp.GetDownloads(), err
}

// DownloadURL is DownloadURLs for one file. It fails with ErrNoFile when key
// names no completed file, and with ErrUnavailable when crate has it and its
// storage is out of reach.
func (c *Client) DownloadURL(ctx context.Context, key string, variants ...string) (*cratev1.Download, error) {
	resp, err := c.Files.GetDownloadURLs(ctx, &cratev1.GetDownloadURLsRequest{Keys: []string{key}, Variants: variants})
	switch {
	case err != nil:
		return nil, err
	case len(resp.GetUnavailableKeys()) > 0:
		return nil, ErrUnavailable
	case len(resp.GetDownloads()) == 0:
		return nil, ErrNoFile
	}
	return resp.GetDownloads()[0], nil
}

// ListOptions select the files that List returns.
type ListOptions struct {
	// Uploader is the user or machine whose files they are, or Backend. Empty
	// lists those of the whole app.
	Uploader string
	// Purpose, when not empty, is the purpose of the files.
	Purpose string
}

// List returns the completed files that o selects, the last completed first,
// fetching pages as the loop asks for them. On failure it yields the error and
// stops.
func (c *Client) List(ctx context.Context, o ListOptions) iter.Seq2[*cratev1.File, error] {
	return func(yield func(*cratev1.File, error) bool) {
		req := &cratev1.BackendServiceListFilesRequest{Uploader: o.Uploader, Purpose: o.Purpose, PageSize: 200}
		for {
			page, err := c.Files.ListFiles(ctx, req)
			if err != nil {
				yield(nil, err)
				return
			}
			for _, f := range page.GetFiles() {
				if !yield(f, nil) {
					return
				}
			}
			if req.PageToken = page.GetNextPageToken(); req.PageToken == "" {
				return
			}
		}
	}
}

// Delete deletes a file of the app, whoever uploaded it. Deleting one that is
// gone succeeds.
func (c *Client) Delete(ctx context.Context, key string) error {
	_, err := c.Files.DeleteFile(ctx, &cratev1.DeleteFileRequest{Key: key})
	return err
}

// Usage returns how many completed files uploader has and how many bytes they
// hold. An empty uploader counts those of the whole app.
func (c *Client) Usage(ctx context.Context, uploader string) (files, bytes int64, err error) {
	u, err := c.Files.GetUsage(ctx, &cratev1.GetUsageRequest{Uploader: uploader})
	return u.GetFiles(), u.GetBytes(), err
}
