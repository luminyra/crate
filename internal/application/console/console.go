// Package console is what the operators' API reads across apps: the counters
// of files and uploads, files in every state, what an uploader holds, how each
// app is configured, and the audit log. What operators change is in package
// files. Who may call either is the API's business.
package console

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/wake"
	"github.com/luminyra/writ"
)

const (
	// Days is how many days of uploads an overview has, today included.
	Days = 30
	// keepDays is how long the counters of a day are kept.
	keepDays = 90
	// DefaultPageSize and MaxPageSize are the sizes of a page of files.
	DefaultPageSize = 50
	MaxPageSize     = 200
	// MaxAuditPageSize is the most audit events of a page.
	MaxAuditPageSize = 100
	// scan is how many files a page looks at when no index holds just those
	// that were asked for.
	scan = 5000
)

// App is what operators see of an app's configuration. It holds no secret.
type App struct {
	ID       string
	Name     string
	Purposes []Purpose
	Limits   file.Limits
	// WebhookHost is that of the app's endpoint, when it is enabled.
	WebhookHost string
}

// Purpose returns the purpose called name.
func (a App) Purpose(name string) (Purpose, bool) {
	i := slices.IndexFunc(a.Purposes, func(p Purpose) bool { return p.Name == name })
	if i < 0 {
		return Purpose{}, false
	}
	return a.Purposes[i], true
}

// Purpose is a purpose of an app, with how its variants are made.
type Purpose struct {
	file.Purpose
	Made []Variant
}

// Variant says how a variant of an image is made.
type Variant struct {
	Name, Resize  string
	Width, Height int
	Format        string
	Quality       int
}

// Held is what the completed files of a purpose hold.
type Held struct {
	App, Purpose string
	file.Usage
	// Configured says that the configuration has the purpose.
	Configured bool
}

// AppHeld is what the completed files of an app hold.
type AppHeld struct {
	App string
	file.Usage
	Purposes []Held
}

// Uploads is what became of the uploads of a while. Bytes are those of the
// completed ones.
type Uploads struct {
	All, Completed, Abandoned, Bytes int64
}

// Pending returns how many are not completed yet.
func (u Uploads) Pending() int64 { return u.All - u.Completed - u.Abandoned }

// Day is the uploads that were allowed on a day in UTC, at whose start Time is.
type Day struct {
	Time time.Time
	Uploads
}

// Overview is what files hold and the uploads of the last Days, the oldest
// first.
type Overview struct {
	Apps  []AppHeld
	Days  []Day
	Total Uploads
}

// Uploader is what is known of whoever uploads to an app.
type Uploader struct {
	App, ID string
	Held    file.Usage
	// Today is what was allowed today, which the backend's is not counted in.
	Today file.Usage
	// Limits bound it, unless it is the backend.
	Limits *file.Limits
	// Deleted says that ward deleted them.
	Deleted bool
}

// Order is how files are listed.
type Order int

// The orders.
const (
	// Newest has the last created first.
	Newest Order = iota
	// Largest has the largest first.
	Largest
)

// Position is that of a file in a list: when it was created or its size, by
// the order, and its key. The zero Position is before every file.
type Position struct {
	CreatedAt time.Time
	Size      int64
	Key       string
}

// Search selects files of an app in any state. Empty fields do not filter.
type Search struct {
	App      string
	Uploader string
	Purpose  string
	// Family is the part of the content type before the slash.
	Family string
	Status file.Status
	// Since is inclusive and Until is not; both are of the creation.
	Since, Until time.Time
	Order        Order
	Size         int
	After        Position
}

// Page is a page of files. Next is the After of the next page, zero on the
// last. A page may be short, or empty, before the last.
type Page struct {
	Files []file.State
	Next  Position
}

// Detail is a file with what its app's configuration and its uploader add.
type Detail struct {
	File file.State
	// Purpose is that of the configuration, when Configured says it has it.
	Purpose         Purpose
	Configured      bool
	UploaderDeleted bool
}

// Store reads files and counters.
type Store interface {
	// Load returns a file, or an error matching file.ErrNotFound.
	Load(ctx context.Context, id file.ID) (*file.File, error)
	// Totals returns what the files of each purpose of apps hold.
	Totals(ctx context.Context, apps []string) ([]Held, error)
	// UploadDays returns the uploads to apps by day, from the day of since on,
	// in any order and without days that had none.
	UploadDays(ctx context.Context, apps []string, since time.Time) ([]Day, error)
	// Search lists up to limit files after q.After, not beyond through unless
	// that is zero.
	Search(ctx context.Context, q Search, through Position, limit int) ([]file.State, error)
	// Edge returns the last of the first n files after q.After that a Search
	// has to look at, or zero when there are fewer, or when an index holds
	// just the files that q asks for.
	Edge(ctx context.Context, q Search, n int) (Position, error)
	// Uploader returns what is known of an uploader on the day of now.
	Uploader(ctx context.Context, app, id string, now time.Time) (Uploader, error)
	// ForgetDays drops the counters of the days before the day of before.
	ForgetDays(ctx context.Context, before time.Time) error
}

// Auditor reads audit events; *wake.Recorder is one.
type Auditor interface {
	Query(ctx context.Context, q wake.Query) (wake.Page, error)
	Retain(ctx context.Context, keep func(stream string) time.Duration) (int64, error)
}

// Service is the use cases.
type Service struct {
	Store Store
	// Apps are the apps of the configuration, in its order.
	Apps  []App
	Audit Auditor
	// KeepAudit is how long audit events are kept; zero is for good.
	KeepAudit time.Duration
	// Layers are the outermost layers of every use case.
	Layers []writ.Layer
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Scan is how many files a page looks at with filters that no index has
	// together. Zero is 5000.
	Scan int

	once sync.Once
	uc   useCases
}

type useCases struct {
	overview writ.Query[GetOverview, Overview]
	search   writ.Query[Search, Page]
	file     writ.Query[GetFile, Detail]
	uploader writ.Query[GetUploader, Uploader]
	events   writ.Query[ListAuditEvents, wake.Page]
}

func (s *Service) useCases() *useCases {
	s.once.Do(func() {
		reads := append(slices.Clone(s.Layers), writ.Validate())
		s.uc = useCases{
			overview: writ.NewQuery("console.Overview", writ.Func[GetOverview, Overview](s.overview), reads...),
			search:   writ.NewQuery("console.Search", writ.Func[Search, Page](s.search), reads...),
			file:     writ.NewQuery("console.File", writ.Func[GetFile, Detail](s.file), reads...),
			uploader: writ.NewQuery("console.Uploader", writ.Func[GetUploader, Uploader](s.uploader), reads...),
			events:   writ.NewQuery("console.AuditEvents", writ.Func[ListAuditEvents, wake.Page](s.auditEvents), reads...),
		}
	})
	return &s.uc
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// App returns the app id, or file.ErrUnknownApp.
func (s *Service) App(id string) (App, error) {
	i := slices.IndexFunc(s.Apps, func(a App) bool { return a.ID == id })
	if i < 0 {
		return App{}, file.ErrUnknownApp
	}
	return s.Apps[i], nil
}

// Housekeep drops counters of days and audit events that are old.
func (s *Service) Housekeep(ctx context.Context) error {
	if err := s.Store.ForgetDays(ctx, s.now().AddDate(0, 0, -keepDays)); err != nil {
		return err
	}
	_, err := s.Audit.Retain(ctx, func(string) time.Duration { return s.KeepAudit })
	return err
}
