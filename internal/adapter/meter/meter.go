// Package meter holds crate's metrics: uploads allowed and refused, and files
// completed and deleted. Every label comes from the configuration or from a
// fixed list, never from a caller.
package meter

import (
	"context"
	"errors"

	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/crate/internal/domain/file"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Metrics implements files.Meter.
type Metrics struct {
	created, refused, completed, stored, deleted metric.Int64Counter
}

var _ files.Meter = (*Metrics)(nil)

// New registers the instruments with p.
func New(p metric.MeterProvider) (*Metrics, error) {
	m, meter := &Metrics{}, p.Meter("github.com/luminyra/crate")
	var failed []error
	for _, c := range []struct {
		dst                     *metric.Int64Counter
		name, unit, description string
	}{
		{&m.created, "crate.uploads.created", "{upload}", "Uploads allowed, by app and purpose."},
		{&m.refused, "crate.uploads.refused", "{upload}", "Uploads refused, by app and reason."},
		{&m.completed, "crate.files.completed", "{file}", "Files completed, by app and purpose."},
		{&m.stored, "crate.files.stored", "By", "Bytes of the files completed, by app and purpose."},
		{&m.deleted, "crate.files.deleted", "{file}", "Completed files deleted, by app, purpose and reason."},
	} {
		var err error
		*c.dst, err = meter.Int64Counter(c.name, metric.WithUnit(c.unit), metric.WithDescription(c.description))
		failed = append(failed, err)
	}
	return m, errors.Join(failed...)
}

func labels(app, purpose string) []attribute.KeyValue {
	return []attribute.KeyValue{attribute.String("app", app), attribute.String("purpose", purpose)}
}

// Created counts an upload allowed.
func (m *Metrics) Created(ctx context.Context, app, purpose string) {
	m.created.Add(ctx, 1, metric.WithAttributes(labels(app, purpose)...))
}

// Refused counts an upload refused for reason, a code of the domain.
func (m *Metrics) Refused(ctx context.Context, app, reason string) {
	m.refused.Add(ctx, 1, metric.WithAttributes(attribute.String("app", app), attribute.String("reason", reason)))
}

// Completed counts a file completed, and its bytes.
func (m *Metrics) Completed(ctx context.Context, s file.State) {
	attrs := metric.WithAttributes(labels(s.App, s.Purpose)...)
	m.completed.Add(ctx, 1, attrs)
	m.stored.Add(ctx, s.Size, attrs)
}

// Deleted counts a completed file deleted.
func (m *Metrics) Deleted(ctx context.Context, s file.State, reason file.Reason) {
	m.deleted.Add(ctx, 1, metric.WithAttributes(append(labels(s.App, s.Purpose), attribute.String("reason", string(reason)))...))
}
