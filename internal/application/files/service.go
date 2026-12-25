package files

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/luminyra/crate/internal/application/audit"
	"github.com/luminyra/crate/internal/domain/file"
	"github.com/luminyra/writ"
)

// MaxBatch is the most parts, or keys, of one call.
const MaxBatch = 100

// Service is crate's use cases.
type Service struct {
	Store   Store
	Storage Storage
	// Variants signs the variants of images. Nil without an imgproxy, when no
	// purpose has variants.
	Variants Variants
	Meter    Meter
	// Apps are the apps crate serves, by ID.
	Apps  map[string]App
	Rules file.Rules
	// AddressTTL is how long the address of a part works.
	AddressTTL time.Duration
	// Layers are the outermost layers of every use case, such as otelwrit's
	// middleware and writ.Log; nil adds none.
	Layers []writ.Layer
	// Commit runs each command that writes in a transaction of the Store and
	// stages the integration events of what it changed in the same one.
	Commit writ.Layer
	// Audit records what operators do. Nil records nothing.
	Audit audit.Recorder
	// Now is the clock. Nil means time.Now.
	Now    func() time.Time
	Logger *slog.Logger

	once sync.Once
	uc   useCases
}

// useCases are the commands and queries, built once.
type useCases struct {
	create   writ.Command[CreateUpload, Upload]
	admit    writ.Command[admitUpload, file.State]
	start    writ.Command[startUpload, file.State]
	complete writ.Command[CompleteUpload, file.State]
	record   writ.Command[recordCompletion, recorded]
	remove   writ.Command[DeleteFile, struct{}]
	erase    writ.Command[eraseFile, erased]
	expire   writ.Command[expireFile, erased]
	uploader writ.Command[UploaderDeleted, struct{}]
	operator writ.Command[DeleteByOperator, erased]
	open     writ.Command[OpenFile, Opened]

	parts     writ.Query[GetPartAddresses, []PartAddress]
	get       writ.Query[GetFile, file.State]
	list      writ.Query[ListFiles, Page]
	downloads writ.Query[GetDownloads, []Download]
	usage     writ.Query[GetUsage, file.Usage]
}

// useCases builds the commands and queries on first use, once the fields are
// set.
func (s *Service) useCases() *useCases {
	s.once.Do(func() {
		// A command that writes: validated, then committed with its events.
		writes := append(slices.Clone(s.Layers), writ.Validate(), s.Commit)
		// A query, or a command that asks the storage and leaves the writing to
		// others, so that no transaction stays open meanwhile.
		plain := append(slices.Clone(s.Layers), writ.Validate())
		s.uc = useCases{
			create:   writ.NewCommand("files.CreateUpload", createUpload{s}, plain...),
			admit:    writ.NewCommand("files.AdmitUpload", admitUploadHandler{s}, writes...),
			start:    writ.NewCommand("files.StartUpload", startUploadHandler{s}, writes...),
			complete: writ.NewCommand("files.CompleteUpload", completeUpload{s}, plain...),
			record:   writ.NewCommand("files.RecordCompletion", recordCompletionHandler{s}, writes...),
			remove:   writ.NewCommand("files.DeleteFile", deleteFile{s}, plain...),
			erase:    writ.NewCommand("files.EraseFile", eraseFileHandler{s}, writes...),
			expire:   writ.NewCommand("files.ExpireFile", expireFileHandler{s}, writes...),
			uploader: writ.NewCommand("files.UploaderDeleted", uploaderDeleted{s}, plain...),
			operator: writ.NewCommand("files.DeleteByOperator", deleteByOperator{s}, writes...),
			open:     writ.NewCommand("files.OpenFile", openFile{s}, writes...),

			parts:     writ.NewQuery("files.GetPartAddresses", writ.Func[GetPartAddresses, []PartAddress](s.partAddresses), plain...),
			get:       writ.NewQuery("files.GetFile", writ.Func[GetFile, file.State](s.getFile), plain...),
			list:      writ.NewQuery("files.ListFiles", writ.Func[ListFiles, Page](s.listFiles), plain...),
			downloads: writ.NewQuery("files.GetDownloads", writ.Func[GetDownloads, []Download](s.getDownloads), plain...),
			usage:     writ.NewQuery("files.GetUsage", writ.Func[GetUsage, file.Usage](s.getUsage), plain...),
		}
	})
	return &s.uc
}

// now returns the time to the microsecond, as PostgreSQL keeps it, so that an
// event and a later read say the same.
func (s *Service) now() time.Time {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	return now().UTC().Truncate(time.Microsecond)
}

// attempts bounds the tries of a change that keeps losing its race. A file
// changes at most three times in its life, so the fourth sees its last state.
const attempts = 4

// retried runs change, which loads a file and saves it guarded by its version,
// again when something else changed the file in between.
func retried[T any](change func() (T, error)) (T, error) {
	for try := 1; ; try++ {
		out, err := change()
		if err == nil || try == attempts || !errors.Is(err, writ.ErrConflict) {
			return out, err
		}
	}
}

// uploadable returns the file of id while parts of it may be sent.
func (s *Service) uploadable(ctx context.Context, id file.ID) (file.State, error) {
	f, err := s.Store.Load(ctx, id)
	if err != nil {
		return file.State{}, err
	}
	if err := f.Uploadable(); err != nil {
		return file.State{}, err
	}
	// The address of a part works for a second at least.
	if f.State().UploadUntil.Sub(s.now()) < time.Second {
		return file.State{}, file.ErrNotFound
	}
	return f.State(), nil
}

// PartAddress is where to send a part of a file.
type PartAddress struct {
	file.Part
	Address
}

// address signs the address of a part of st, which works no longer than the
// upload can be completed.
func (s *Service) address(st file.State, p file.Part) (PartAddress, error) {
	a, err := s.Storage.PartAddress(st, p, min(s.AddressTTL, st.UploadUntil.Sub(s.now())))
	return PartAddress{Part: p, Address: a}, err
}
