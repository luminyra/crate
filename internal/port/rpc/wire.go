package rpc

import (
	"encoding/base64"
	"strings"
	"time"

	cratev1 "github.com/luminyra/crate/api/gen/go/crate/v1"
	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/domain/file"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var statuses = map[file.Status]cratev1.FileStatus{
	file.Pending: cratev1.FileStatus_FILE_STATUS_PENDING,
	file.Ready:   cratev1.FileStatus_FILE_STATUS_READY,
}

func timestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

func fileOf(s file.State) *cratev1.File {
	return &cratev1.File{
		Key: s.Key, Uploader: s.Uploader, Purpose: s.Purpose, Name: s.Name, ContentType: s.ContentType, Size: s.Size, Sha256: s.SHA256,
		Status: statuses[s.Status], CreateTime: timestamp(s.CreatedAt), CompleteTime: timestamp(s.CompletedAt), ExpireTime: timestamp(s.DueAt()),
	}
}

func partsOf(parts []files.PartAddress) []*cratev1.PartAddress {
	out := make([]*cratev1.PartAddress, len(parts))
	for i, p := range parts {
		out[i] = &cratev1.PartAddress{
			Number: int32(p.Number), Offset: p.Offset, Size: p.Size, //nolint:gosec // At most file.MaxParts.
			Method: p.Method, Url: p.URL, Headers: p.Headers, ExpireTime: timestamp(p.ExpiresAt),
		}
	}
	return out
}

// The page token is the last file's completion time and key.
func pageToken(c files.Cursor) string {
	if c.Key == "" {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString([]byte(c.CompletedAt.UTC().Format(time.RFC3339Nano) + " " + c.Key))
}

func cursorOf(token string) (files.Cursor, error) {
	if token == "" {
		return files.Cursor{}, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(token)
	stamp, key, ok := strings.Cut(string(b), " ")
	t, terr := time.Parse(time.RFC3339Nano, stamp)
	if err != nil || !ok || terr != nil || !file.ValidKey(key) {
		return files.Cursor{}, file.Invalid("page_token", "The page token is invalid.")
	}
	return files.Cursor{CompletedAt: t, Key: key}, nil
}
