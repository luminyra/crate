package rpc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	adminv1 "github.com/luminyra/crate/api/gen/go/crate/admin/v1"
	"github.com/luminyra/crate/internal/application/console"
	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/wake"
	ward "github.com/luminyra/ward/sdk"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Admin implements AdminService. The middleware has let in only operators
// whose roles allow the method; see Operators.
type Admin struct {
	adminv1.UnimplementedAdminServiceServer
	Console *console.Service
	Files   *files.Service
}

// GetOperator returns who is calling.
func (s *Admin) GetOperator(ctx context.Context, _ *adminv1.GetOperatorRequest) (*adminv1.Operator, error) {
	op := operatorOf(ctx)
	return &adminv1.Operator{UserId: op.ID, Name: op.Name, Admin: op.Admin}, nil
}

var downloads = map[file.Access]adminv1.Downloads{
	file.ToApp: adminv1.Downloads_DOWNLOADS_APP, file.ToBackend: adminv1.Downloads_DOWNLOADS_BACKEND,
}

// ListApps lists the apps as they are configured.
func (s *Admin) ListApps(context.Context, *adminv1.ListAppsRequest) (*adminv1.ListAppsResponse, error) {
	out := &adminv1.ListAppsResponse{}
	for _, a := range s.Console.Apps {
		app := &adminv1.App{AppId: a.ID, Name: a.Name, Limits: limitsOf(a.Limits), WebhookHost: a.WebhookHost}
		for _, p := range a.Purposes {
			x := &adminv1.Purpose{
				Name: p.Name, Downloads: downloads[p.Downloads], RetentionSeconds: int64(p.Retention / time.Second), KeepDeleted: p.KeepDeleted,
				Variants: variantsOf(p.Made),
			}
			if p.Uploaders.Users {
				x.Uploaders = append(x.Uploaders, "users")
			}
			if p.Uploaders.Machines {
				x.Uploaders = append(x.Uploaders, "machines")
			}
			for _, t := range slices.Sorted(maps.Keys(p.Types)) {
				x.Types = append(x.Types, &adminv1.TypeLimit{ContentType: t, MaxSize: p.Types[t]})
			}
			app.Purposes = append(app.Purposes, x)
		}
		out.Apps = append(out.Apps, app)
	}
	return out, nil
}

func limitsOf(l file.Limits) *adminv1.Limits {
	return &adminv1.Limits{DailyUploads: l.Uploads, DailyBytes: l.Bytes}
}

func variantsOf(list []console.Variant) []*adminv1.Variant {
	var out []*adminv1.Variant
	for _, v := range list {
		out = append(out, &adminv1.Variant{
			Name: v.Name, Resize: v.Resize, Width: int32(v.Width), Height: int32(v.Height), //nolint:gosec // At most imgproxy.MaxSide.
			Format: v.Format, Quality: int32(v.Quality), //nolint:gosec // At most 100.
		})
	}
	return out
}

// GetOverview returns the counters.
func (s *Admin) GetOverview(ctx context.Context, r *adminv1.GetOverviewRequest) (*adminv1.Overview, error) {
	o, err := s.Console.Overview(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	out := &adminv1.Overview{Total: uploadsOf("", o.Total)}
	for _, a := range o.Apps {
		app := &adminv1.AppUsage{AppId: a.App, Files: a.Files, Bytes: a.Bytes}
		for _, p := range a.Purposes {
			app.Purposes = append(app.Purposes, &adminv1.PurposeUsage{Purpose: p.Purpose, Files: p.Files, Bytes: p.Bytes, Configured: p.Configured})
		}
		out.Apps = append(out.Apps, app)
	}
	for _, d := range o.Days {
		out.Days = append(out.Days, uploadsOf(d.Time.Format(time.DateOnly), d.Uploads))
	}
	return out, nil
}

func uploadsOf(day string, u console.Uploads) *adminv1.UploadDay {
	return &adminv1.UploadDay{Day: day, Uploads: u.All, Completed: u.Completed, Abandoned: u.Abandoned, Pending: u.Pending(), CompletedBytes: u.Bytes}
}

var states = map[adminv1.FileState]file.Status{
	adminv1.FileState_FILE_STATE_UNSPECIFIED: "", adminv1.FileState_FILE_STATE_PENDING: file.Pending,
	adminv1.FileState_FILE_STATE_READY: file.Ready, adminv1.FileState_FILE_STATE_DELETED: file.Deleted,
}

var orders = map[adminv1.FileOrder]console.Order{
	adminv1.FileOrder_FILE_ORDER_UNSPECIFIED: console.Newest, adminv1.FileOrder_FILE_ORDER_NEWEST: console.Newest,
	adminv1.FileOrder_FILE_ORDER_LARGEST: console.Largest,
}

func instant(t *timestamppb.Timestamp) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.AsTime()
}

// ListFiles lists files in every state.
func (s *Admin) ListFiles(ctx context.Context, r *adminv1.ListFilesRequest) (*adminv1.ListFilesResponse, error) {
	q := console.Search{
		App: r.GetAppId(), Uploader: strings.TrimSpace(r.GetUploader()), Purpose: r.GetPurpose(), Family: r.GetTypeFamily(),
		Since: instant(r.GetSince()), Until: instant(r.GetUntil()), Size: int(r.GetPageSize()),
	}
	var ok bool
	if q.Status, ok = states[r.GetState()]; !ok {
		return nil, file.Invalid("state", "The state is unknown.")
	}
	if q.Order, ok = orders[r.GetOrder()]; !ok {
		return nil, file.Invalid("order", "The order is unknown.")
	}
	var err error
	if q.After, err = positionOf(r.GetPageToken(), q.Order); err != nil {
		return nil, err
	}
	page, err := s.Console.Search(ctx, q)
	if err != nil {
		return nil, err
	}
	out := &adminv1.ListFilesResponse{NextPageToken: positionToken(page.Next, q.Order)}
	for _, f := range page.Files {
		out.Files = append(out.Files, adminFile(f))
	}
	return out, nil
}

// positionToken is the last file's creation time or size, by the order, and its
// key.
func positionToken(p console.Position, o console.Order) string {
	if p.Key == "" {
		return ""
	}
	at := p.CreatedAt.UTC().Format(time.RFC3339Nano)
	if o == console.Largest {
		at = strconv.FormatInt(p.Size, 10)
	}
	return base64.RawURLEncoding.EncodeToString([]byte(at + " " + p.Key))
}

func positionOf(token string, o console.Order) (console.Position, error) {
	if token == "" {
		return console.Position{}, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(token)
	at, key, ok := strings.Cut(string(b), " ")
	p := console.Position{Key: key}
	var perr error
	if o == console.Largest {
		p.Size, perr = strconv.ParseInt(at, 10, 64)
	} else {
		p.CreatedAt, perr = time.Parse(time.RFC3339Nano, at)
	}
	if err != nil || !ok || perr != nil || !file.ValidKey(key) {
		return console.Position{}, file.Invalid("page_token", "The page token is invalid.")
	}
	return p, nil
}

func kindOf(uploader string) adminv1.UploaderKind {
	switch {
	case uploader == file.Backend:
		return adminv1.UploaderKind_UPLOADER_KIND_BACKEND
	case ward.IsMachineID(uploader):
		return adminv1.UploaderKind_UPLOADER_KIND_MACHINE
	}
	return adminv1.UploaderKind_UPLOADER_KIND_USER
}

func adminFile(s file.State) *adminv1.File {
	f := &adminv1.File{
		AppId: s.App, Key: s.Key, Uploader: s.Uploader, UploaderKind: kindOf(s.Uploader), Purpose: s.Purpose, Name: s.Name,
		ContentType: s.ContentType, Size: s.Size, CreateTime: timestamp(s.CreatedAt), CompleteTime: timestamp(s.CompletedAt), DeleteTime: timestamp(s.DeletedAt),
	}
	for state, status := range states {
		if status == s.Status {
			f.State = state
		}
	}
	if s.Status != file.Deleted {
		f.ExpireTime = timestamp(s.DueAt())
	}
	return f
}

// GetFile returns everything known of a file.
func (s *Admin) GetFile(ctx context.Context, r *adminv1.GetFileRequest) (*adminv1.FileDetail, error) {
	d, err := s.Console.File(ctx, file.ID{App: r.GetAppId(), Key: r.GetKey()})
	if err != nil {
		return nil, err
	}
	count, size := d.File.Parts()
	out := &adminv1.FileDetail{
		File: adminFile(d.File), Sha256: d.File.SHA256, Object: d.File.String(), PartCount: int32(count), PartSize: size, //nolint:gosec // At most file.MaxParts.
		UploadId: d.File.UploadID, UploadUntil: timestamp(d.File.UploadUntil), Downloads: adminv1.Downloads_DOWNLOADS_BACKEND,
		PurposeConfigured: d.Configured, UploaderDeleted: d.UploaderDeleted,
	}
	if d.Configured {
		out.Downloads = downloads[d.Purpose.Downloads]
	}
	if file.Image(d.File.ContentType) {
		out.Variants = variantsOf(d.Purpose.Made)
	}
	return out, nil
}

// id returns the file that a request names, of an app that crate serves.
func (s *Admin) id(app, key string) (file.ID, error) {
	a, err := s.Console.App(app)
	if err != nil {
		return file.ID{}, err
	}
	return file.ID{App: a.ID, Key: key}, console.GetFile{App: a.ID, Key: key}.Validate()
}

// OpenFile returns addresses of a file.
func (s *Admin) OpenFile(ctx context.Context, r *adminv1.OpenFileRequest) (*adminv1.OpenFileResponse, error) {
	id, err := s.id(r.GetAppId(), r.GetKey())
	if err != nil {
		return nil, err
	}
	o, err := s.Files.OpenFile(ctx, files.OpenFile{ID: id, Attachment: r.GetAttachment(), Reason: r.GetReason()})
	if err != nil {
		return nil, err
	}
	return &adminv1.OpenFileResponse{Url: o.URL, ExpireTime: timestamp(o.ExpiresAt), VariantUrls: o.Variants}, nil
}

// DeleteFile deletes a file.
func (s *Admin) DeleteFile(ctx context.Context, r *adminv1.DeleteFileRequest) (*adminv1.DeleteFileResponse, error) {
	id, err := s.id(r.GetAppId(), r.GetKey())
	if err != nil {
		return nil, err
	}
	f, err := s.Files.DeleteByOperator(ctx, id, r.GetReason())
	if err != nil {
		return nil, err
	}
	return &adminv1.DeleteFileResponse{File: adminFile(f)}, nil
}

// GetUser returns what a user or machine holds.
func (s *Admin) GetUser(ctx context.Context, r *adminv1.GetUserRequest) (*adminv1.User, error) {
	u, err := s.Console.Uploader(ctx, r.GetAppId(), r.GetUserId())
	if err != nil {
		return nil, err
	}
	out := &adminv1.User{
		AppId: u.App, UserId: u.ID, Kind: kindOf(u.ID), Files: u.Held.Files, Bytes: u.Held.Bytes,
		TodayUploads: u.Today.Files, TodayBytes: u.Today.Bytes, Deleted: u.Deleted,
	}
	if u.Limits != nil {
		out.Limits = limitsOf(*u.Limits)
	}
	return out, nil
}

// ListAuditEvents lists what operators did.
func (s *Admin) ListAuditEvents(ctx context.Context, r *adminv1.ListAuditEventsRequest) (*adminv1.ListAuditEventsResponse, error) {
	page, err := s.Console.AuditEvents(ctx, wake.Query{
		Stream: r.GetAppId(), ActorID: strings.TrimSpace(r.GetActorId()), Action: r.GetAction(), ResourceID: strings.TrimSpace(r.GetResourceId()),
		Since: instant(r.GetSince()), Until: instant(r.GetUntil()), Limit: int(r.GetPageSize()), Cursor: r.GetPageToken(),
	})
	if err != nil {
		return nil, err
	}
	out := &adminv1.ListAuditEventsResponse{NextPageToken: page.Next}
	for _, e := range page.Events {
		event := &adminv1.AuditEvent{
			Id: e.ID, AppId: e.Stream, Time: timestamp(e.OccurredAt), ActorKind: string(e.Actor.Kind), ActorId: e.Actor.ID,
			Action: e.Action, ResourceType: e.Resource.Type, ResourceId: e.Resource.ID, Outcome: string(e.Outcome), Reason: e.Reason,
			Attributes: map[string]string{}, ClientIp: e.Client.IP,
		}
		for k, v := range e.Attrs {
			switch v := v.(type) {
			case string:
				event.Attributes[k] = v
			case json.Number:
				event.Attributes[k] = v.String()
			default:
				event.Attributes[k] = fmt.Sprint(v)
			}
		}
		out.Events = append(out.Events, event)
	}
	return out, nil
}
