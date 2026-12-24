package crate

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	cratev1 "github.com/luminyra/crate/api/gen/go/crate/v1"
	"github.com/luminyra/resil"
)

// Upload is a file to upload.
type Upload struct {
	// Uploader is the user or machine that the file will belong to. Empty is
	// the app itself.
	Uploader string
	// Purpose is one of the app's purposes in crate's configuration, which must
	// take the ContentType, such as application/pdf.
	Purpose     string
	ContentType string
	// Size is the exact size in bytes. Zero finds it out from a reader that
	// can seek, such as an *os.File.
	Size int64
	// SHA256 is optional: the Base64 SHA-256 of the file, which the storage
	// checks when the file is sent in one part.
	SHA256 string
	// Name is optional: the name under which browsers save the file.
	Name string
}

const (
	// batch is how many addresses are asked for at a time.
	batch = 100
	// spare is how long an address must still work to begin a part with it.
	spare = time.Minute
	// tries is how often a part is sent.
	tries = 4
)

// Upload uploads size bytes from r and returns the completed file. A large file
// goes in parts, one after another, each held in memory so that it can be sent
// again after a failure; a small one is streamed, and sent again only from a
// reader that can seek. When Upload fails, it deletes what it began.
func (c *Client) Upload(ctx context.Context, u Upload, r io.Reader) (*cratev1.File, error) {
	seeker, _ := r.(io.Seeker)
	if u.Size == 0 && seeker != nil {
		var err error
		if u.Size, err = rest(seeker); err != nil {
			return nil, fmt.Errorf("crate: size of the file: %w", err)
		}
	}
	if u.Size <= 0 {
		return nil, errors.New("crate: Upload needs the size of the file")
	}
	up, err := c.Files.CreateUpload(ctx, &cratev1.BackendServiceCreateUploadRequest{
		Uploader: u.Uploader, Purpose: u.Purpose, ContentType: u.ContentType, Size: u.Size, Sha256: u.SHA256, Name: u.Name,
	})
	if err != nil {
		return nil, err
	}
	f, err := c.send(ctx, up, r, seeker)
	if err != nil {
		// Also when ctx has ended.
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return nil, errors.Join(err, c.Delete(undo, up.GetFile().GetKey()))
	}
	return f, nil
}

// rest returns how many bytes are left in s.
func rest(s io.Seeker) (int64, error) {
	at, err := s.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, err
	}
	end, err := s.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, err
	}
	_, err = s.Seek(at, io.SeekStart)
	return end - at, err
}

func (c *Client) send(ctx context.Context, up *cratev1.CreateUploadResponse, r io.Reader, seeker io.Seeker) (*cratev1.File, error) {
	key := up.GetFile().GetKey()
	if up.GetPartCount() == 1 {
		if len(up.GetParts()) != 1 {
			return nil, errors.New("crate: the upload has no address")
		}
		if err := c.sendWhole(ctx, up.GetParts()[0], r, seeker); err != nil {
			return nil, err
		}
	} else if err := c.sendParts(ctx, up, r); err != nil {
		return nil, err
	}
	// A reader with more than was announced is a mistake that would go
	// unnoticed.
	if n, err := io.ReadFull(r, make([]byte, 1)); n > 0 {
		return nil, errors.New("crate: the file is longer than its Size")
	} else if !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("crate: read the file: %w", err)
	}
	return c.Files.CompleteUpload(ctx, &cratev1.CompleteUploadRequest{Key: key})
}

// sendWhole sends a file of one part.
func (c *Client) sendWhole(ctx context.Context, p *cratev1.PartAddress, r io.Reader, seeker io.Seeker) error {
	if seeker == nil {
		return c.put(ctx, p, io.LimitReader(r, p.GetSize()))
	}
	start, err := seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		return fmt.Errorf("crate: read the file: %w", err)
	}
	return retry(ctx, func(ctx context.Context) error {
		if _, err := seeker.Seek(start, io.SeekStart); err != nil {
			return resil.Stop(fmt.Errorf("crate: read the file: %w", err))
		}
		return c.put(ctx, p, io.LimitReader(r, p.GetSize()))
	})
}

// sendParts sends the parts of a large file in turn.
func (c *Client) sendParts(ctx context.Context, up *cratev1.CreateUploadResponse, r io.Reader) error {
	known := up.GetParts()
	buf := make([]byte, up.GetPartSize())
	for n := int32(1); n <= up.GetPartCount(); n++ {
		if len(known) == 0 || time.Until(known[0].GetExpireTime().AsTime()) < spare {
			var err error
			if known, err = c.addresses(ctx, up, n); err != nil {
				return err
			}
		}
		p := known[0]
		known = known[1:]
		if p.GetNumber() != n || p.GetSize() > int64(len(buf)) {
			return errors.New("crate: the address of another part")
		}
		part := buf[:p.GetSize()]
		if _, err := io.ReadFull(r, part); err != nil {
			return fmt.Errorf("crate: read the file: %w", err)
		}
		if err := retry(ctx, func(ctx context.Context) error { return c.put(ctx, p, bytes.NewReader(part)) }); err != nil {
			return err
		}
	}
	return nil
}

// addresses returns the addresses of the parts from number on.
func (c *Client) addresses(ctx context.Context, up *cratev1.CreateUploadResponse, from int32) ([]*cratev1.PartAddress, error) {
	var numbers []int32
	for n := from; n <= up.GetPartCount() && len(numbers) < batch; n++ {
		numbers = append(numbers, n)
	}
	resp, err := c.Files.GetPartAddresses(ctx, &cratev1.GetPartAddressesRequest{Key: up.GetFile().GetKey(), Numbers: numbers})
	if err != nil {
		return nil, err
	}
	if len(resp.GetParts()) != len(numbers) {
		return nil, errors.New("crate: addresses of parts are missing")
	}
	return resp.GetParts(), nil
}

func retry(ctx context.Context, send func(context.Context) error) error {
	return resil.Retry{Attempts: tries, Delay: 200 * time.Millisecond, MaxDelay: 5 * time.Second}.Do(ctx, send)
}

// body tells when the transport is done with a request's body, which may be
// after the response: only then may what it reads be used again.
type body struct {
	io.Reader
	once sync.Once
	done chan struct{}
}

func (b *body) Close() error {
	b.once.Do(func() { close(b.done) })
	return nil
}

// put sends one part. An error that another try cannot mend is marked with
// resil.Stop.
func (c *Client) put(ctx context.Context, p *cratev1.PartAddress, r io.Reader) error {
	b := &body{Reader: r, done: make(chan struct{})}
	req, err := http.NewRequestWithContext(ctx, p.GetMethod(), p.GetUrl(), b)
	if err != nil {
		return resil.Stop(fmt.Errorf("crate: the address of a part: %w", withoutURL(err)))
	}
	for k, v := range p.GetHeaders() {
		req.Header.Set(k, v)
	}
	req.ContentLength = p.GetSize()
	resp, err := cmp.Or(c.Storage, http.DefaultClient).Do(req)
	if err != nil {
		<-b.done
		return fmt.Errorf("crate: send part %d: %w", p.GetNumber(), withoutURL(err))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	<-b.done
	switch {
	case resp.StatusCode < 300:
		return nil
	case resp.StatusCode >= 500, resp.StatusCode == http.StatusTooManyRequests, resp.StatusCode == http.StatusRequestTimeout:
		return fmt.Errorf("crate: send part %d: the storage answered %d", p.GetNumber(), resp.StatusCode)
	}
	return resil.Stop(fmt.Errorf("crate: send part %d: the storage answered %d", p.GetNumber(), resp.StatusCode))
}

// withoutURL drops the address from an error of net/http: whoever reads it in a
// log could use it.
func withoutURL(err error) error {
	if e, ok := errors.AsType[*url.Error](err); ok {
		return e.Err
	}
	return err
}
