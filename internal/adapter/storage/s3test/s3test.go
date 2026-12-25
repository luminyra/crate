// Package s3test is an object storage in the test's own process that speaks as
// much of the S3 protocol as crate and its clients use: PUT, GET, HEAD and
// DELETE of whole objects, and multipart uploads, in two buckets. It checks what
// a real one enforces of a presigned request, its signature over the size, the
// type and the checksum, and its expiry, so that tests need no S3 server.
package s3test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/resil"
	"github.com/luminyra/silo"
)

// The buckets and the credentials of every Server. What is in Other has its name
// and a colon before its key.
const (
	Bucket          = "files"
	Other           = "archive"
	AccessKeyID     = "test-key-id"
	SecretAccessKey = "test-secret"
	Region          = "auto"
)

// File is an object that the server holds.
type File struct {
	ContentType string
	Data        []byte
}

type upload struct {
	key, contentType string
	parts            map[int][]byte
}

// Server is the storage. Its methods are safe for concurrent use.
type Server struct {
	url string

	mu       sync.Mutex
	files    map[string]File
	uploads  map[string]*upload
	seq      int
	requests []string // METHOD key
	down     bool
	onHead   func(key string)
}

// New starts a server, which the test's end stops.
func New(t testing.TB) *Server {
	t.Helper()
	s := &Server{files: map[string]File{}, uploads: map[string]*upload{}}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

// Config returns the settings that reach the server, without waiting between
// retries.
func (s *Server) Config() silo.Config {
	return silo.Config{
		Endpoint: s.url, Region: Region, Bucket: Bucket, AccessKeyID: AccessKeyID, SecretAccessKey: SecretAccessKey,
		Retry: &resil.Retry{Attempts: 1},
	}
}

// SetDown makes the server answer everything with 503, or not.
func (s *Server) SetDown(down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = down
}

// OnHead calls fn during every HEAD, once the server looked at the file and
// before it answers.
func (s *Server) OnHead(fn func(key string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onHead = fn
}

// Put stores a file, as an upload would.
func (s *Server) Put(key string, f File) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[key] = f
}

// File returns the file at key, and false when there is none.
func (s *Server) File(key string) (File, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.files[key]
	return f, ok
}

// Uploads returns how many multipart uploads are neither completed nor aborted.
func (s *Server) Uploads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.uploads)
}

// Requests returns the requests so far, such as "HEAD <key>".
func (s *Server) Requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

// ServeHTTP answers a request for an object.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key, ok := strings.CutPrefix(r.URL.Path, "/"+Bucket+"/")
	if !ok {
		if key, ok = strings.CutPrefix(r.URL.Path, "/"+Other+"/"); ok {
			key = Other + ":" + key
		}
	}
	if !ok || key == "" {
		refuse(w, http.StatusNotFound, "NoSuchBucket")
		return
	}
	s.mu.Lock()
	s.requests = append(s.requests, r.Method+" "+key)
	down := s.down
	s.mu.Unlock()
	if down {
		refuse(w, http.StatusServiceUnavailable, "ServiceUnavailable")
		return
	}
	if err := authorized(s.Config(), key, r); err != nil {
		refuse(w, http.StatusForbidden, "AccessDenied")
		return
	}
	q := r.URL.Query()
	switch {
	case r.Method == http.MethodPost && q.Has("uploads"):
		s.start(w, r, key)
	case q.Has("uploadId"):
		s.multipart(w, r, key, q)
	case r.Method == http.MethodPut:
		s.put(w, r, key)
	case r.Method == http.MethodHead, r.Method == http.MethodGet:
		s.get(w, r, key)
	case r.Method == http.MethodDelete:
		s.mu.Lock()
		delete(s.files, key)
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		refuse(w, http.StatusMethodNotAllowed, "MethodNotAllowed")
	}
}

func (s *Server) put(w http.ResponseWriter, r *http.Request, key string) {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		refuse(w, http.StatusBadRequest, "IncompleteBody")
		return
	}
	if want := r.Header.Get("X-Amz-Checksum-Sha256"); want != "" {
		if sum := sha256.Sum256(data); base64.StdEncoding.EncodeToString(sum[:]) != want {
			refuse(w, http.StatusBadRequest, "BadDigest")
			return
		}
	}
	s.Put(key, File{ContentType: r.Header.Get("Content-Type"), Data: data})
	w.WriteHeader(http.StatusOK)
}

func (s *Server) get(w http.ResponseWriter, r *http.Request, key string) {
	s.mu.Lock()
	f, found := s.files[key]
	onHead := s.onHead
	s.mu.Unlock()
	if r.Method == http.MethodHead && onHead != nil {
		onHead(key)
	}
	if !found {
		refuse(w, http.StatusNotFound, "NoSuchKey")
		return
	}
	w.Header().Set("Content-Type", f.ContentType)
	for param, header := range overrides {
		if v := r.URL.Query().Get(param); v != "" {
			w.Header().Set(header, v)
		}
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(f.Data)))
	if r.Method == http.MethodGet {
		_, _ = w.Write(f.Data)
	}
}

func (s *Server) start(w http.ResponseWriter, r *http.Request, key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	id := "upload-" + strconv.Itoa(s.seq)
	s.uploads[id] = &upload{key: key, contentType: r.Header.Get("Content-Type"), parts: map[int][]byte{}}
	_, _ = fmt.Fprintf(w, "<InitiateMultipartUploadResult><UploadId>%s</UploadId></InitiateMultipartUploadResult>", id)
}

// multipart answers a request about one multipart upload.
func (s *Server) multipart(w http.ResponseWriter, r *http.Request, key string, q url.Values) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		refuse(w, http.StatusBadRequest, "IncompleteBody")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.uploads[q.Get("uploadId")]
	if u == nil || u.key != key {
		refuse(w, http.StatusNotFound, "NoSuchUpload")
		return
	}
	switch r.Method {
	case http.MethodPut:
		n, err := strconv.Atoi(q.Get("partNumber"))
		if err != nil || n < 1 || n > silo.MaxParts {
			refuse(w, http.StatusBadRequest, "InvalidArgument")
			return
		}
		u.parts[n] = body
		w.Header().Set("ETag", etag(body))
	case http.MethodGet:
		var out struct {
			XMLName xml.Name `xml:"ListPartsResult"`
			Part    []silo.Part
		}
		for _, n := range slices.Sorted(maps.Keys(u.parts)) {
			out.Part = append(out.Part, silo.Part{Number: n, ETag: etag(u.parts[n]), Size: int64(len(u.parts[n]))})
		}
		_ = xml.NewEncoder(w).Encode(out)
	case http.MethodDelete:
		delete(s.uploads, q.Get("uploadId"))
		w.WriteHeader(http.StatusNoContent)
	case http.MethodPost:
		var in struct {
			Part []silo.Part
		}
		var data bytes.Buffer
		err := xml.Unmarshal(body, &in)
		for i, p := range in.Part {
			part, ok := u.parts[p.Number]
			if !ok || strings.Trim(p.ETag, `"`) != strings.Trim(etag(part), `"`) {
				err = errors.New("another part")
			}
			if i < len(in.Part)-1 && len(part) < silo.MinPartSize {
				refuse(w, http.StatusBadRequest, "EntityTooSmall")
				return
			}
			data.Write(part)
		}
		if err != nil || len(in.Part) == 0 {
			refuse(w, http.StatusBadRequest, "InvalidPart")
			return
		}
		s.files[key] = File{ContentType: u.contentType, Data: data.Bytes()}
		delete(s.uploads, q.Get("uploadId"))
		_, _ = fmt.Fprint(w, `<CompleteMultipartUploadResult><ETag>"done"</ETag></CompleteMultipartUploadResult>`)
	default:
		refuse(w, http.StatusMethodNotAllowed, "MethodNotAllowed")
	}
}

func etag(data []byte) string { return fmt.Sprintf(`"%x"`, sha256.Sum256(data)) }

// overrides are the query parameters that set headers of a response.
var overrides = map[string]string{
	"response-content-type":        "Content-Type",
	"response-content-disposition": "Content-Disposition",
	"response-cache-control":       "Cache-Control",
}

func refuse(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, "<Error><Code>%s</Code></Error>", code)
}

// authorized checks a request. One signed in its headers must name the key ID
// and the current time. A presigned one must not have expired, and must be the
// one that signing the request as it arrived gives: silo, whose own tests hold
// it to the examples of AWS, signs it again.
func authorized(cfg silo.Config, key string, r *http.Request) error {
	q := r.URL.Query()
	if q.Get("X-Amz-Signature") == "" {
		at, err := time.Parse(amzDate, r.Header.Get("X-Amz-Date"))
		if err != nil {
			return err
		}
		if time.Since(at).Abs() > 15*time.Minute {
			return errors.New("skewed")
		}
		if !strings.Contains(r.Header.Get("Authorization"), "Credential="+AccessKeyID+"/") {
			return errors.New("unsigned")
		}
		return nil
	}
	at, err := time.Parse(amzDate, q.Get("X-Amz-Date"))
	if err != nil {
		return err
	}
	seconds, err := strconv.Atoi(q.Get("X-Amz-Expires"))
	if err != nil {
		return err
	}
	ttl := time.Duration(seconds) * time.Second
	if time.Now().After(at.Add(ttl)) {
		return errors.New("expired")
	}
	cfg.Now = func() time.Time { return at }
	if strings.HasPrefix(key, Other+":") {
		cfg.Bucket = Other
	}
	client, err := silo.New(cfg)
	if err != nil {
		return err
	}
	want, err := presign(client, strings.TrimPrefix(key, Other+":"), ttl, r, q)
	if err != nil {
		return err
	}
	u, err := url.Parse(want.URL)
	if err != nil {
		return err
	}
	if u.Query().Get("X-Amz-Signature") != q.Get("X-Amz-Signature") {
		return errors.New("another signature")
	}
	return nil
}

// presign signs the request r as it arrived.
func presign(client *silo.Client, key string, ttl time.Duration, r *http.Request, q url.Values) (silo.Presigned, error) {
	switch {
	case r.Method == http.MethodPut && q.Has("uploadId"):
		n, err := strconv.Atoi(q.Get("partNumber"))
		if err != nil {
			return silo.Presigned{}, err
		}
		return client.Upload(key, q.Get("uploadId")).PresignPart(n, r.ContentLength, ttl)
	case r.Method == http.MethodPut:
		return client.PresignPut(key, r.ContentLength, ttl, silo.PutOptions{
			ContentType: r.Header.Get("Content-Type"), ChecksumSHA256: r.Header.Get("X-Amz-Checksum-Sha256"),
		})
	case r.Method == http.MethodGet:
		return client.PresignGet(key, ttl, silo.ResponseHeaders{
			ContentType: q.Get("response-content-type"), ContentDisposition: q.Get("response-content-disposition"),
			CacheControl: q.Get("response-cache-control"),
		})
	}
	return silo.Presigned{}, fmt.Errorf("no presigned %s", r.Method)
}

const amzDate = "20060102T150405Z"
