//go:build integration

package e2e

import (
	"bytes"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	adminv1 "github.com/luminyra/crate/api/gen/go/crate/admin/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

// dial opens a bare connection to crate's gRPC API.
func (e *env) dial() *grpc.ClientConn {
	e.t.Helper()
	conn, err := grpc.NewClient(e.addrs["grpc"].String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// TestAdminAccess calls every method of AdminService as everyone who might
// try, and the other services with an operator's token.
func TestAdminAccess(t *testing.T) {
	e := start(t)
	conn := e.dial()
	code := func(token, method string) codes.Code {
		ctx := t.Context()
		if token != "" {
			ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
		}
		// An empty request suits every method: what it lacks comes after the
		// caller is let in.
		return status.Code(conn.Invoke(ctx, method, &emptypb.Empty{}, &emptypb.Empty{}))
	}
	admin, viewer := e.operator("root", "crate.admin"), e.operator("eve", "crate.viewer")
	setter := e.operator("sam", "crate.settings")
	adminsOnly := []string{"OpenFile", "DeleteFile"}
	sets := []string{"CreateApp", "UpdateApp", "SetWardKey", "DeleteApp", "CreateAppKey", "RevokeAppKey", "SaveWebhook", "DeleteWebhook"}
	seen := 0
	for _, m := range adminv1.AdminService_ServiceDesc.Methods {
		method := "/" + adminv1.AdminService_ServiceDesc.ServiceName + "/" + m.MethodName
		for who, token := range map[string]string{"no one": "", "a backend": shopKey, "a user": e.token("shop", "root"), "an app's machine": e.token("shop", machine), "nonsense": "x.y.z"} {
			if got := code(token, method); got != codes.Unauthenticated {
				t.Errorf("%s as %s: %s", m.MethodName, who, got)
			}
		}
		for who, token := range map[string]string{
			"no role": e.operator("mallory"), "another role": e.operator("mallory", "admin", "bell.admin"), "a machine": e.operator(machine, "crate.admin"),
		} {
			if got := code(token, method); got != codes.PermissionDenied {
				t.Errorf("%s with %s: %s", m.MethodName, who, got)
			}
		}
		denied := code(viewer, method) == codes.PermissionDenied
		if denied != slices.Contains(append(adminsOnly, sets...), m.MethodName) {
			t.Errorf("%s as a viewer: denied %v", m.MethodName, denied)
		}
		if denied {
			seen++
		}
		for who, x := range map[string]struct {
			token string
			not   []string
		}{"an admin": {admin, sets}, "one who changes settings": {setter, adminsOnly}} {
			got := code(x.token, method)
			if slices.Contains(x.not, m.MethodName) {
				if got != codes.PermissionDenied {
					t.Errorf("%s as %s: %s", m.MethodName, who, got)
				}
			} else if got != codes.OK && got != codes.NotFound && got != codes.InvalidArgument {
				t.Errorf("%s as %s: %s", m.MethodName, who, got)
			}
		}
	}
	if seen != len(adminsOnly)+len(sets) {
		t.Errorf("%d methods need more than a viewer, not %d", seen, len(adminsOnly)+len(sets))
	}
	// The console's token opens nothing else.
	for _, method := range []string{"/crate.v1.FileService/ListFiles", "/crate.v1.BackendService/ListFiles"} {
		if got := code(admin, method); got != codes.Unauthenticated {
			t.Errorf("%s as an operator: %s", method, got)
		}
	}

	// Only pages of the configured origin may call it, and only it.
	preflight := func(origin, path string) (int, string) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodOptions, "http://"+e.addrs["http"].String()+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "POST")
		req.Header.Set("Access-Control-Request-Headers", "authorization,content-type")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin")
	}
	const page = "https://console.test"
	if code, allowed := preflight(page, "/v1/admin/apps/shop/files/ada/K:delete"); code != http.StatusNoContent || allowed != page {
		t.Errorf("preflight: %d %q", code, allowed)
	}
	for _, x := range [][2]string{{"https://evil.test", "/v1/admin/operator"}, {page, "/v1/files"}, {page, "/v1/backend/files"}} {
		if code, allowed := preflight(x[0], x[1]); code < 400 || allowed != "" {
			t.Errorf("preflight of %v: %d %q", x, code, allowed)
		}
	}
	for origin, want := range map[string]int{page: http.StatusNotFound, "https://evil.test": http.StatusForbidden} {
		header := http.Header{"Origin": {origin}, "Sec-Fetch-Site": {"cross-site"}}
		if a := e.call("POST", "/v1/admin/apps/shop/files/ada/K:delete", admin, header, map[string]string{"reason": "x"}, nil); a.status != want {
			t.Errorf("a call from %s: %d %s", origin, a.status, a.body)
		}
	}
}

// TestAdminOff checks that without console.app there is no AdminService.
func TestAdminOff(t *testing.T) {
	e := startWith(t, "")
	admin := e.operator("root", "crate.admin")
	ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+admin)
	if _, err := adminv1.NewAdminServiceClient(e.dial()).GetOperator(ctx, &adminv1.GetOperatorRequest{}); err == nil {
		t.Error("served without a console")
	}
	if a := e.call("GET", "/v1/admin/operator", admin, nil, nil, nil); a.status != http.StatusNotFound {
		t.Errorf("HTTP: %d", a.status)
	}
}

type adminFile struct {
	AppID, Key, Uploader, UploaderKind, Purpose, Name, ContentType, Size, State string
	CreateTime, CompleteTime, DeleteTime                                        string
}

type auditJSON struct {
	Events []struct {
		ActorKind, ActorID, Action, ResourceType, ResourceID, Outcome, Reason, AppID, ClientIP string
		Attributes                                                                             map[string]string
	}
	NextPageToken string
}

// TestAdmin looks at files as an operator, opens one and deletes it.
func TestAdmin(t *testing.T) {
	e := start(t)
	ada := unique("ada")
	adas := e.token("shop", ada)
	picture := pngOf(t, 60, 40)
	first := e.upload(adas, "avatar", "image/png", picture)
	contract := e.upload(adas, "contract", "application/pdf", []byte("%PDF-1.7"))
	third := e.upload(e.token("shop", machine), "avatar", "image/png", picture)
	var pending uploadJSON
	if a := e.call("POST", "/v1/files/uploads", adas, nil, map[string]any{"purpose": "avatar", "contentType": "image/png", "size": 9}, &pending); a.status != http.StatusOK {
		t.Fatalf("%d %s", a.status, a.body)
	}
	admin, viewer := e.operator("root", "crate.admin"), e.operator("eve", "crate.viewer")
	get := func(path string, out any) {
		t.Helper()
		if a := e.call("GET", path, viewer, nil, nil, out); a.status != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, a.status, a.body)
		}
	}

	var me struct {
		UserID, Name string
		Admin        bool
	}
	get("/v1/admin/operator", &me)
	if me.UserID != "eve" || me.Name != "name-of-eve" || me.Admin {
		t.Errorf("%+v", me)
	}
	if a := e.call("GET", "/v1/admin/operator", admin, nil, nil, &me); a.status != http.StatusOK || !me.Admin {
		t.Errorf("%d %+v", a.status, me)
	}

	var apps struct {
		Apps []struct {
			AppID, Name, WebhookHost string
			Limits                   struct{ DailyUploads string }
			Purposes                 []struct {
				Name, Downloads string
				Uploaders       []string
				Types           []struct{ ContentType, MaxSize string }
				KeepDeleted     bool
			}
		}
	}
	get("/v1/admin/apps", &apps)
	slices.Reverse(apps.Apps) // blog comes first.
	if len(apps.Apps) != 2 || apps.Apps[0].AppID != "shop" || apps.Apps[0].Name != "Shop" || apps.Apps[0].Limits.DailyUploads != "20" || !strings.HasPrefix(apps.Apps[0].WebhookHost, "127.0.0.1:") {
		t.Fatalf("%+v", apps)
	}
	if p := apps.Apps[0].Purposes[1]; p.Name != "contract" || p.Downloads != "DOWNLOADS_BACKEND" || !p.KeepDeleted || !slices.Equal(p.Uploaders, []string{"users"}) ||
		p.Types[0].ContentType != "application/pdf" || p.Types[0].MaxSize != "104857600" {
		t.Errorf("%+v", p)
	}
	for _, secret := range []string{shopKey, blogKey, "whsec_", e.s3Secret} {
		if a := e.call("GET", "/v1/admin/apps", admin, nil, nil, nil); bytes.Contains(a.body, []byte(secret)) {
			t.Errorf("a secret: %s", a.body)
		}
	}

	var overview struct {
		Apps []struct {
			AppID, Files, Bytes string
			Purposes            []struct{ Purpose, Files, Bytes string }
		}
		Days  []struct{ Day, Uploads, Completed, Pending string }
		Total struct{ Uploads, Completed, Pending, Abandoned string }
	}
	get("/v1/admin/overview?app_id=shop", &overview)
	size := 2*len(picture) + 8
	if len(overview.Apps) != 1 || overview.Apps[0].Files != "3" || overview.Apps[0].Bytes != strconv.Itoa(size) || overview.Apps[0].Purposes[0].Files != "2" ||
		len(overview.Days) != 30 || overview.Total.Uploads != "4" || overview.Total.Completed != "3" || overview.Total.Pending != "1" {
		t.Errorf("%+v", overview)
	}

	list := func(query string) (keys []string) {
		t.Helper()
		token := ""
		for {
			var page struct {
				Files         []adminFile
				NextPageToken string
			}
			get("/v1/admin/apps/shop/files?page_size=2&"+query+"&page_token="+token, &page)
			for _, f := range page.Files {
				if f.AppID != "shop" {
					t.Errorf("%+v", f)
				}
				keys = append(keys, f.Key)
			}
			if token = page.NextPageToken; token == "" {
				return keys
			}
		}
	}
	hour := url.QueryEscape(time.Now().Add(-time.Hour).UTC().Format(time.RFC3339))
	for query, want := range map[string][]string{
		"":                         {pending.File.Key, third.Key, contract.Key, first.Key},
		"uploader=" + ada:          {pending.File.Key, contract.Key, first.Key},
		"purpose=contract":         {contract.Key},
		"type_family=image":        {pending.File.Key, third.Key, first.Key},
		"state=FILE_STATE_PENDING": {pending.File.Key},
		"type_family=image&state=FILE_STATE_READY": {third.Key, first.Key},
		"since=" + hour: {pending.File.Key, third.Key, contract.Key, first.Key},
		"until=" + hour: nil,
	} {
		if got := list(query); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", query, got, want)
		}
	}
	if got := list("order=FILE_ORDER_LARGEST"); len(got) != 4 || got[3] != contract.Key || got[2] != pending.File.Key {
		t.Errorf("the largest: %v", got)
	}
	for _, query := range []string{"page_size=201", "page_token=x", "uploader=a%2Fb", "state=99", "order=99", "purpose=%00", "order=FILE_ORDER_LARGEST&uploader=" + ada} {
		if a := e.call("GET", "/v1/admin/apps/shop/files?"+query, viewer, nil, nil, nil); a.status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", query, a.status, a.body)
		}
	}
	for _, path := range []string{"/v1/admin/apps/none/files", "/v1/admin/overview?app_id=none", "/v1/admin/apps/none/users/ada", "/v1/admin/apps/blog/files/" + first.Key} {
		if a := e.call("GET", path, admin, nil, nil, nil); a.status != http.StatusNotFound {
			t.Errorf("%s: %d %s", path, a.status, a.body)
		}
	}

	var detail struct {
		File                               adminFile
		Object, PartSize, Downloads        string
		PartCount                          int
		PurposeConfigured, UploaderDeleted bool
	}
	get("/v1/admin/apps/shop/files/"+third.Key, &detail)
	if detail.File.Key != third.Key || detail.File.UploaderKind != "UPLOADER_KIND_MACHINE" || detail.File.State != "FILE_STATE_READY" || detail.File.CompleteTime == "" ||
		detail.Object != "shop/"+third.Key || detail.PartCount != 1 || detail.Downloads != "DOWNLOADS_APP" || !detail.PurposeConfigured {
		t.Errorf("%+v", detail)
	}
	var user struct {
		Kind, Files, Bytes, TodayUploads string
		Limits                           struct{ DailyUploads string }
	}
	get("/v1/admin/apps/shop/users/"+ada, &user)
	if user.Kind != "UPLOADER_KIND_USER" || user.Files != "2" || user.Bytes != strconv.Itoa(len(picture)+8) || user.TodayUploads != "3" || user.Limits.DailyUploads != "20" {
		t.Errorf("%+v", user)
	}

	// Only an admin opens a file, and each time is recorded.
	path := "/v1/admin/apps/shop/files/" + contract.Key
	if a := e.call("POST", path+":open", viewer, nil, map[string]any{}, nil); a.status != http.StatusForbidden || a.reason() != "CRATE_FORBIDDEN" {
		t.Errorf("a viewer opens: %d %s", a.status, a.body)
	}
	var opened struct {
		URL        string
		ExpireTime time.Time
	}
	a := e.call("POST", path+":open", admin, nil, map[string]any{"attachment": true}, &opened)
	if a.status != http.StatusOK || time.Until(opened.ExpireTime) > 5*time.Minute {
		t.Fatalf("open: %d %s", a.status, a.body)
	}
	if code, header, body := fetch(t, opened.URL); code != http.StatusOK || string(body) != "%PDF-1.7" || header.Get("Content-Disposition") != "attachment" {
		t.Errorf("%d %q %v", code, body, header)
	}

	// Only an admin deletes, for a reason, as the app's backend would.
	path = "/v1/admin/apps/shop/files/" + first.Key
	if a := e.call("POST", path+":delete", viewer, nil, map[string]any{"reason": "spam"}, nil); a.status != http.StatusForbidden {
		t.Errorf("a viewer deletes: %d %s", a.status, a.body)
	}
	if a := e.call("POST", path+":delete", admin, nil, map[string]any{}, nil); a.status != http.StatusBadRequest || a.reason() != "CRATE_INVALID_ARGUMENT" {
		t.Errorf("without a reason: %d %s", a.status, a.body)
	}
	var deleted struct{ File adminFile }
	if a := e.call("POST", path+":delete", admin, nil, map[string]any{"reason": "spam"}, &deleted); a.status != http.StatusOK || deleted.File.State != "FILE_STATE_DELETED" || deleted.File.DeleteTime == "" {
		t.Fatalf("delete: %d %s", a.status, a.body)
	}
	eventually(t, "the file to be removed", func() bool { return !e.stored("shop", first.Key) })
	e.hook.wait(t, "deleted shop "+first.Key+" operator")
	if got := e.downloads(adas, []string{first.Key}).Downloads; len(got) != 0 {
		t.Error("a deleted file has an address")
	}

	var log auditJSON
	get("/v1/admin/audit?page_size=1", &log)
	if len(log.Events) != 1 || log.NextPageToken == "" {
		t.Fatalf("%+v", log)
	}
	if x := log.Events[0]; x.ActorID != "root" || x.ActorKind != "user" || x.Action != "file.delete" || x.ResourceID != first.Key || x.Reason != "spam" || x.AppID != "shop" ||
		x.Attributes["uploader"] != ada || x.Attributes["size"] != strconv.Itoa(len(picture)) || x.ClientIP != "127.0.0.1" {
		t.Errorf("%+v", x)
	}
	next := log.NextPageToken
	log = auditJSON{}
	get("/v1/admin/audit?page_size=1&page_token="+next, &log)
	if len(log.Events) != 1 || log.Events[0].Action != "file.open" || log.Events[0].ResourceID != contract.Key {
		t.Errorf("%+v", log)
	}
	for query, want := range map[string]int{
		"app_id=blog": 2, "app_id=shop": 5, "actor_id=root": 2, "actor_id=eve": 0, "action=file.open": 1, "resource_id=" + first.Key: 1, "until=" + hour: 0, "since=" + hour: 7,
	} {
		log = auditJSON{}
		if get("/v1/admin/audit?"+query, &log); len(log.Events) != want {
			t.Errorf("%s: %d events, want %d", query, len(log.Events), want)
		}
	}
	for _, query := range []string{"page_size=101", "page_token=x", "action=file.delete&page_token=" + next, "actor_id=%00"} {
		if a := e.call("GET", "/v1/admin/audit?"+query, viewer, nil, nil, nil); a.status != http.StatusBadRequest || a.reason() != "CRATE_INVALID_ARGUMENT" {
			t.Errorf("%s: %d %s", query, a.status, a.body)
		}
	}

	// The app's own API is as before.
	if f, err := e.shop.File(t.Context(), contract.Key); err != nil || f.GetUploader() != ada {
		t.Error(f, err)
	}
	if err := e.shop.Delete(t.Context(), third.Key); err != nil {
		t.Error(err)
	}
}
