//go:build integration

package files_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/crate/internal/adapter/persistence"
	"github.com/luminyra/crate/internal/adapter/storage"
	"github.com/luminyra/crate/internal/adapter/storage/s3test"
	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/application/settings"
	"github.com/luminyra/crate/internal/domain/file"
)

// lists has the configuration list buckets besides the default one.
func (f *fixture) lists(buckets ...string) {
	f.t.Helper()
	st, err := storage.New(storage.Config{Config: f.s3.Config(), Buckets: buckets, Timeout: 5 * time.Second, Lifetime: time.Hour, Window: time.Hour})
	if err != nil {
		f.t.Fatal(err)
	}
	f.s.Storage = st
}

// A bucket that the configuration does not list any more keeps its own files out
// of reach, and no others: neither in a batch of downloads nor in the clean-up.
func TestBucketGone(t *testing.T) {
	f := setUp(t)
	ada := user("shop", "ada")
	good := f.upload(ada, "photo", 10)
	f.lists(s3test.Other)
	apps := maps.Clone(f.s.Apps.(served))
	shop := apps["shop"]
	shop.Purposes = maps.Clone(shop.Purposes)
	photo := shop.Purposes["photo"]
	photo.Bucket = s3test.Other
	shop.Purposes["photo"] = photo
	apps["shop"], f.s.Apps = shop, apps
	var lost []file.State
	for range 30 {
		lost = append(lost, f.upload(ada, "photo", 10))
	}
	f.lists()

	got, err := f.s.Downloads(f.ctx, ada, []string{lost[0].Key, good.Key, "ada/none"}, nil)
	if err != nil || len(got) != 2 || !got[0].Unavailable || got[0].File.Key != lost[0].Key || got[0].URL != "" || got[1].Unavailable || got[1].URL == "" {
		t.Errorf("downloads: %+v, %v", got, err)
	}
	// Whoever may not read it does not hear of it.
	if got, err := f.s.Downloads(f.ctx, user("blog", "ada"), []string{lost[0].Key}, nil); err != nil || len(got) != 0 {
		t.Errorf("downloads of another app: %+v, %v", got, err)
	}
	if _, err := f.create(ada, "photo", 10); !errors.Is(err, file.ErrUnavailable) {
		t.Errorf("an upload to the bucket: %v", err)
	}

	for _, x := range append(slices.Clone(lost), good) { // the good one last.
		if err := f.s.DeleteFile(f.ctx, ada, x.Key); err != nil {
			t.Fatal(err)
		}
		f.advance(time.Second)
	}
	if err := f.s.CleanUp(f.ctx, 10); !errors.Is(err, file.ErrUnavailable) {
		t.Errorf("clean-up: %v", err)
	}
	if f.stored(good) {
		t.Error("a deleted file waits behind those of a bucket that is gone")
	}
	gone, err := persistence.New(f.db).Astray(f.ctx, []string{f.s3.Config().Bucket})
	if err != nil || !maps.Equal(gone, map[string]int64{s3test.Other: 30}) {
		t.Errorf("files astray: %v, %v", gone, err)
	}

	// Listed again, they go too.
	f.lists(s3test.Other)
	f.advance(48 * time.Hour)
	f.cleanUp()
	if gone, err = persistence.New(f.db).Astray(f.ctx, []string{f.s3.Config().Bucket}); err != nil || len(gone) != 0 || f.rows() != 0 {
		t.Errorf("once it is listed again: %v, %v, %d rows", gone, err, f.rows())
	}
}

// lagging is a replica that has the rules of before until it is refreshed.
type lagging struct {
	served
	now served
}

func (l *lagging) Refresh(context.Context) error {
	l.served = l.now
	return nil
}

func operators(f *fixture) *settings.Service {
	return &settings.Service{Store: persistence.New(f.db).Settings(), Buckets: []string{f.s3.Config().Bucket}, Imgproxy: true}
}

// A replica that has not heard yet that a purpose or an app is gone takes no file
// for it: nobody would ever delete that.
func TestUploadAfterRemoval(t *testing.T) {
	f := setUp(t)
	set, limits := operators(f), f.s.Apps.(served)["shop"].Limits
	photo := f.s.Apps.(served)["shop"].Purposes["photo"]
	stored := photo
	stored.Variants, stored.Bucket = nil, ""
	with, err := set.UpdateApp(f.ctx, settings.UpdateApp{App: "shop", Enabled: true, Purposes: []file.Purpose{stored}, Limits: limits})
	if err != nil {
		t.Fatal(err)
	}
	before := files.App{Revision: with.Revision, Purposes: map[string]file.Purpose{"photo": photo}, Limits: limits}
	f.s.Apps = served{"shop": before}
	f.upload(user("shop", "ada"), "photo", 10)
	if _, err := set.UpdateApp(f.ctx, settings.UpdateApp{App: "shop", Revision: with.Revision, Enabled: true, Limits: limits}); !errors.Is(err, file.ErrPurposeInUse) {
		t.Fatalf("removed a purpose with a file: %v", err)
	}
	if err := f.s.UploaderDeleted(f.ctx, "shop", "ada"); err != nil {
		t.Fatal(err)
	}
	without, err := set.UpdateApp(f.ctx, settings.UpdateApp{App: "shop", Revision: with.Revision, Enabled: true, Limits: limits})
	if err != nil {
		t.Fatal(err)
	}
	if err := set.DeleteApp(f.ctx, "blog"); err != nil {
		t.Fatal(err)
	}
	late := func() {
		f.s.Apps = &lagging{served{"shop": before, "blog": {Purposes: before.Purposes, Limits: limits}}, served{"shop": {Revision: without.Revision, Limits: limits}}}
	}
	for app, want := range map[string]error{"shop": file.ErrUnknownPurpose, "blog": file.ErrUnknownApp} {
		for _, c := range []files.Caller{user(app, "bob"), backend(app)} {
			late()
			if _, err := f.create(c, "photo", 10); !errors.Is(err, want) {
				t.Errorf("%s after the removal: %v, want %v", app, err, want)
			}
		}
	}
	if n, err := f.db.Get[int](f.ctx, "SELECT count(*) FROM files WHERE uploader <> 'ada'"); err != nil || n != 0 {
		t.Errorf("%d files of what is gone, %v", n, err)
	}
	// Another change, such as of the limits, is only followed.
	again, err := set.UpdateApp(f.ctx, settings.UpdateApp{App: "shop", Revision: without.Revision, Enabled: true, Purposes: []file.Purpose{stored}, Limits: limits})
	if err != nil {
		t.Fatal(err)
	}
	f.s.Apps = &lagging{served{"shop": before}, served{"shop": {Revision: again.Revision, Purposes: before.Purposes, Limits: limits}}}
	f.upload(user("shop", "bob"), "photo", 10)
}

// Of uploads and the removal of their purpose at the same time, either the
// purpose stays or no file of it is there.
func TestUploadsDuringRemoval(t *testing.T) {
	f := setUp(t)
	set, app := operators(f), f.s.Apps.(served)["shop"]
	stored := app.Purposes["photo"]
	stored.Variants, stored.Bucket = nil, ""
	for round := range 10 {
		now, err := set.App(f.ctx, "shop")
		if err != nil {
			t.Fatal(err)
		}
		with, err := set.UpdateApp(f.ctx, settings.UpdateApp{App: "shop", Revision: now.Revision, Enabled: true, Purposes: []file.Purpose{stored}, Limits: app.Limits})
		if err != nil {
			t.Fatal(err)
		}
		app.Revision = with.Revision
		f.s.Apps = served{"shop": app}
		var wg sync.WaitGroup
		for i := range 6 {
			wg.Go(func() {
				who := user("shop", "u"+strconv.Itoa(round)+"-"+strconv.Itoa(i))
				if _, err := f.create(who, "photo", 10); err != nil && !errors.Is(err, file.ErrSettingsChanged) {
					t.Error(err)
				}
			})
		}
		_, removed := set.UpdateApp(f.ctx, settings.UpdateApp{App: "shop", Revision: with.Revision, Enabled: true, Limits: app.Limits})
		wg.Wait()
		used, err := set.Store.PurposesUsed(f.ctx, "shop")
		if err != nil || (removed == nil) != (len(used) == 0) || removed != nil && !errors.Is(removed, file.ErrPurposeInUse) {
			t.Fatalf("removal: %v, purposes with files %v, %v", removed, used, err)
		}
		if _, err := f.db.Exec(f.ctx, "DELETE FROM files"); err != nil {
			t.Fatal(err)
		}
	}
}
