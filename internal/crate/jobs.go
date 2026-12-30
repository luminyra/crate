package crate

import (
	"cmp"
	"context"
	"log/slog"
	"time"

	"github.com/luminyra/crate/internal/application/console"
	"github.com/luminyra/crate/internal/application/files"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/oteltick"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/tick"
)

// cleanUpTimeout bounds a run of the clean-up; the next goes on with what is
// left.
const cleanUpTimeout = 4 * time.Minute

// housekeepingEvery is how often old counters and audit events are dropped.
const housekeepingEvery = time.Hour

// jobs are what crate does every so often. Every replica runs them: each claims
// the files that it takes.
type jobs struct{ *tick.Scheduler }

func newJobs(c *ioc.Container) jobs {
	cfg, service, ins := c.Need[Config]().CleanUp, c.Need[*files.Service](), c.Need[*telemetry.Instruments]()
	s := &tick.Scheduler{Observe: oteltick.Observe(ins, nil), Logger: c.Need[*slog.Logger]()}
	s.Add(oteltick.Job(ins, tick.Job{
		Name: "crate.clean-up", Schedule: interval(cfg.Interval), Overlap: tick.Skip, Timeout: cleanUpTimeout,
		Run: func(ctx context.Context) error { return service.CleanUp(ctx, cfg.Batch) },
	}))
	// Also without a console: the counters go on, so that one can come later.
	housekeeper := c.Need[*console.Service]()
	s.Add(oteltick.Job(ins, tick.Job{
		Name: "crate.housekeeping", Schedule: interval(housekeepingEvery), Overlap: tick.Skip, Timeout: cleanUpTimeout, Run: housekeeper.Housekeep,
	}))
	s.Add(oteltick.Job(ins, tick.Job{
		Name: "crate.deleted-apps", Schedule: interval(cmp.Or(c.Need[Options]().AppSweep, time.Hour)), Overlap: tick.Skip, Timeout: cleanUpTimeout, Run: newSweep(c).Run,
	}))
	return jobs{s}
}

// run runs the jobs until ctx ends, which cancels those at work: they go on at
// the next start.
func (j jobs) run(ctx context.Context) error {
	if err := j.Start(ctx); err != nil {
		return err
	}
	<-ctx.Done()
	return j.Close()
}

// interval runs a job every so often from the start on. Unlike tick.Every, it
// does not run at the same instant on every replica.
type interval time.Duration

// Next implements tick.Schedule.
func (d interval) Next(after time.Time) time.Time { return after.Add(time.Duration(d)) }
