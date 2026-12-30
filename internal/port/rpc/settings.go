package rpc

import (
	"context"
	"errors"
	"maps"
	"net/url"
	"slices"
	"time"

	"github.com/luminyra/conf/stored"
	adminv1 "github.com/luminyra/crate/api/gen/go/crate/admin/v1"
	"github.com/luminyra/crate/internal/application/settings"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/hail"
	ward "github.com/luminyra/ward/sdk/go"
)

// The methods of AdminService about the apps, their keys and their webhooks. None of them returns a secret, but for CreateAppKey the key that it
// made.

// InUse tells which settings are in use, as *live.Settings does.
type InUse interface {
	InUse(app string) (settings.App, bool)
	WebhookProblem(app string) error
	// Endpoint returns where the events of an app go.
	Endpoint(ctx context.Context, app string) (hail.Endpoint, error)
}

// problem says in English why settings are not in use, without a value of them.
func problem(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, stored.ErrSealed):
		return "The secrets cannot be opened with the keys of [secrets] in crate's configuration. Enter them again."
	case errors.Is(err, file.ErrInvalid):
		return "The stored settings are not valid for this version of crate. Save them again."
	}
	return "The stored settings cannot be read. Save them again."
}

// inUse returns a with the rules that crate uses in place of those that it
// cannot read, from which an operator goes on who saves it anew. Without any it
// has none.
func (s *Admin) inUse(a settings.App) settings.App {
	if a.Problem != nil {
		if now, ok := s.Live.InUse(a.ID); ok {
			a.Rules = now.Rules
		}
	}
	return a
}

func (s *Admin) view(ctx context.Context, a settings.App, p ward.AppProfile) *adminv1.App {
	out := &adminv1.App{AppId: a.ID, Name: p.Name, IconUrl: p.IconURL, Enabled: a.Enabled, Limits: limitsOf(a.Limits), Problem: problem(a.Problem)}
	for _, x := range a.Purposes {
		out.Purposes = append(out.Purposes, purposeOf(x))
	}
	if ep, err := s.Live.Endpoint(ctx, a.ID); err == nil {
		// The path or the query of the URL may hold a secret.
		if u, err := url.Parse(ep.URL); err == nil {
			out.WebhookHost = u.Host
		}
	}
	if a.Problem != nil {
		_, inUse := s.Live.InUse(a.ID)
		out.Stopped = !inUse
	}
	return out
}

func (s *Admin) ListApps(ctx context.Context, _ *adminv1.ListAppsRequest) (*adminv1.ListAppsResponse, error) {
	apps, err := s.Settings.Apps(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(apps))
	for i, a := range apps {
		ids[i], apps[i] = a.ID, s.inUse(a)
	}
	profiles := s.Settings.Profiles(ctx, ids...)
	out := &adminv1.ListAppsResponse{Buckets: s.Settings.Buckets, VariantsAvailable: s.Settings.Imgproxy}
	for _, a := range apps {
		out.Apps = append(out.Apps, s.view(ctx, a, profiles[a.ID]))
	}
	return out, nil
}

func (s *Admin) appSettings(ctx context.Context, a settings.App, err error) (*adminv1.AppSettings, error) {
	if err != nil {
		return nil, err
	}
	a = s.inUse(a)
	out := &adminv1.AppSettings{
		App: s.view(ctx, a, s.Settings.Profiles(ctx, a.ID)[a.ID]), Revision: a.Revision, WardKeyHint: a.WardKeyHint,
		CreateTime: timestamp(a.CreateTime), UpdateTime: timestamp(a.UpdateTime),
	}
	if _, err := a.OpenWardKey(s.Settings.Secrets); err != nil {
		out.WardKeyProblem = problem(err)
	}
	return out, nil
}

// purposeOf returns a purpose as the API has it.
func purposeOf(p file.Purpose) *adminv1.Purpose {
	out := &adminv1.Purpose{
		Name: p.Name, Downloads: downloads[p.Downloads], RetentionSeconds: int64(p.Retention / time.Second), KeepDeleted: p.KeepDeleted,
		Variants: variantsOf(p.Variants), Bucket: p.Bucket, Closed: p.Closed,
	}
	if p.Uploaders.Users {
		out.Uploaders = append(out.Uploaders, "users")
	}
	if p.Uploaders.Machines {
		out.Uploaders = append(out.Uploaders, "machines")
	}
	for _, t := range slices.Sorted(maps.Keys(p.Types)) {
		out.Types = append(out.Types, &adminv1.TypeLimit{ContentType: t, MaxSize: p.Types[t]})
	}
	return out
}

// purposeIn reads a purpose of a request. What it holds, UpdateApp checks.
func purposeIn(x *adminv1.Purpose) (file.Purpose, error) {
	out := file.Purpose{Name: x.GetName(), Types: map[string]int64{}, KeepDeleted: x.GetKeepDeleted(), Bucket: x.GetBucket(), Closed: x.GetClosed()}
	for _, u := range x.GetUploaders() {
		switch u {
		case "users":
			out.Uploaders.Users = true
		case "machines":
			out.Uploaders.Machines = true
		default:
			return out, file.Invalid("purposes", "The uploaders of a purpose are users and machines.")
		}
	}
	for access, wire := range downloads {
		if wire == x.GetDownloads() {
			out.Downloads = access
		}
	}
	for _, t := range x.GetTypes() {
		if _, twice := out.Types[t.GetContentType()]; twice {
			return out, file.Invalid("purposes", "The purpose "+x.GetName()+": "+t.GetContentType()+" is listed twice.")
		}
		out.Types[t.GetContentType()] = t.GetMaxSize()
	}
	const longest = 100 * 365 * 24 * time.Hour
	if s := x.GetRetentionSeconds(); s < 0 || s > int64(longest/time.Second) {
		return out, file.Invalid("purposes", "The purpose "+x.GetName()+": the retention may be up to 100 years.")
	}
	out.Retention = time.Duration(x.GetRetentionSeconds()) * time.Second
	for _, v := range x.GetVariants() {
		out.Variants = append(out.Variants, file.Variant{
			Name: v.GetName(), Resize: v.GetResize(), Width: int(v.GetWidth()), Height: int(v.GetHeight()), Format: v.GetFormat(), Quality: int(v.GetQuality()),
		})
	}
	return out, nil
}

func (s *Admin) GetApp(ctx context.Context, r *adminv1.GetAppRequest) (*adminv1.AppSettings, error) {
	a, err := s.Settings.App(ctx, r.GetAppId())
	return s.appSettings(ctx, a, err)
}

func (s *Admin) CreateApp(ctx context.Context, r *adminv1.CreateAppRequest) (*adminv1.AppSettings, error) {
	a, err := s.Settings.CreateApp(ctx, settings.CreateApp{App: r.GetAppId()})
	return s.appSettings(ctx, a, err)
}

func (s *Admin) UpdateApp(ctx context.Context, r *adminv1.UpdateAppRequest) (*adminv1.AppSettings, error) {
	c := settings.UpdateApp{App: r.GetAppId(), Revision: r.GetRevision(), Enabled: r.GetEnabled(),
		Limits: file.Limits{Uploads: r.GetLimits().GetDailyUploads(), Bytes: r.GetLimits().GetDailyBytes()}}
	for _, x := range r.GetPurposes() {
		p, err := purposeIn(x)
		if err != nil {
			return nil, err
		}
		c.Purposes = append(c.Purposes, p)
	}
	a, err := s.Settings.UpdateApp(ctx, c)
	return s.appSettings(ctx, a, err)
}

func (s *Admin) SetWardKey(ctx context.Context, r *adminv1.SetWardKeyRequest) (*adminv1.AppSettings, error) {
	a, err := s.Settings.SetWardKey(ctx, settings.SetWardKey{App: r.GetAppId(), Key: r.GetKey()})
	return s.appSettings(ctx, a, err)
}

func (s *Admin) DeleteApp(ctx context.Context, r *adminv1.DeleteAppRequest) (*adminv1.DeleteAppResponse, error) {
	return &adminv1.DeleteAppResponse{}, s.Settings.DeleteApp(ctx, r.GetAppId())
}

func keyOf(k settings.Key) *adminv1.AppKey {
	return &adminv1.AppKey{KeyId: k.ID, Name: k.Name, Hint: k.Hint, CreateTime: timestamp(k.CreateTime), CreatedBy: k.CreatedBy}
}

func (s *Admin) ListAppKeys(ctx context.Context, r *adminv1.ListAppKeysRequest) (*adminv1.ListAppKeysResponse, error) {
	keys, err := s.Settings.Keys(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	out := &adminv1.ListAppKeysResponse{}
	for _, k := range keys {
		out.Keys = append(out.Keys, keyOf(k))
	}
	return out, nil
}

func (s *Admin) CreateAppKey(ctx context.Context, r *adminv1.CreateAppKeyRequest) (*adminv1.CreateAppKeyResponse, error) {
	k, err := s.Settings.CreateKey(ctx, settings.CreateKey{App: r.GetAppId(), Name: r.GetName()})
	if err != nil {
		return nil, err
	}
	return &adminv1.CreateAppKeyResponse{Key: keyOf(k.Key), Secret: k.Secret}, nil
}

func (s *Admin) RevokeAppKey(ctx context.Context, r *adminv1.RevokeAppKeyRequest) (*adminv1.RevokeAppKeyResponse, error) {
	return &adminv1.RevokeAppKeyResponse{}, s.Settings.RevokeKey(ctx, r.GetAppId(), r.GetKeyId())
}

func (s *Admin) webhook(w settings.Webhook, err error) (*adminv1.WebhookSettings, error) {
	if err != nil {
		return nil, err
	}
	out := &adminv1.WebhookSettings{Enabled: w.Enabled, Revision: w.Revision, Settings: w.Plain, SecretHints: w.Hints, UpdateTime: timestamp(w.UpdateTime)}
	switch _, sealed := w.Secrets(s.Settings.Secrets, w.Binding()); {
	case w.Problem != nil:
		out.Problem = problem(w.Problem)
	case sealed != nil: // also of one that is turned off.
		out.Problem = problem(sealed)
	default:
		out.Problem = problem(s.Live.WebhookProblem(w.App))
	}
	return out, nil
}

func (s *Admin) GetWebhook(ctx context.Context, r *adminv1.GetWebhookRequest) (*adminv1.WebhookSettings, error) {
	return s.webhook(s.Settings.Webhook(ctx, r.GetAppId()))
}

func (s *Admin) SaveWebhook(ctx context.Context, r *adminv1.SaveWebhookRequest) (*adminv1.WebhookSettings, error) {
	return s.webhook(s.Settings.SaveWebhook(ctx, settings.SaveWebhook{
		App: r.GetAppId(), Revision: r.GetRevision(), Enabled: r.GetEnabled(),
		Plain: r.GetSettings(), Secrets: r.GetSecrets(), Keep: r.GetKeepSecrets(),
	}))
}

func (s *Admin) DeleteWebhook(ctx context.Context, r *adminv1.DeleteWebhookRequest) (*adminv1.DeleteWebhookResponse, error) {
	return &adminv1.DeleteWebhookResponse{}, s.Settings.DeleteWebhook(ctx, r.GetAppId())
}
