// Package rundelete deletes old runs. What is due is marked in the run's row
// (run.Deletion*), and what is marked is deleted, the row last: when a step
// fails or the server stops, the next pass finds the mark and goes on. Every
// step may be repeated.
//
// It is given the periods. Which runs are due and not held is the answer of
// Runs, where files are the knowledge of Files.
package rundelete

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/retention"
	"github.com/loykin/piper/internal/schedule"
)

type Projects interface {
	List(ctx context.Context) ([]*project.ExecutionProject, error)
}

type Schedules interface {
	ListWithMaxRuns(ctx context.Context) ([]*schedule.Schedule, error)
}

type Runs interface {
	CountDue(ctx context.Context, projectID string, due run.Due) (run.DueCount, error)
	HeldBy(ctx context.Context, projectID, runID string) (string, error)
	MarkDue(ctx context.Context, projectID string, due run.Due, limit int) (int, error)
	MarkOver(ctx context.Context, projectID, scheduleID string, keep, limit int) (int, error)
	Deleting(ctx context.Context, projectID, after string, limit int) ([]run.Deleting, error)
	FilesDeleted(ctx context.Context, projectID, runID string, at time.Time) error
	DeleteRun(ctx context.Context, projectID, runID string) error
}

type Files interface {
	DeleteRun(ctx context.Context, projectID, runID string) error
}

type Metrics interface {
	PurgeRuns(ctx context.Context, projectID string, runIDs []string) error
}

// Periods count from the end of a run; 0 is never.
type Periods struct {
	Runs  time.Duration // the run with all it has
	Files time.Duration // only its files
}

func (p Periods) due(now time.Time) run.Due {
	var due run.Due
	if p.Runs > 0 {
		due.Runs = now.Add(-p.Runs)
	}
	if p.Files > 0 {
		due.Files = now.Add(-p.Files)
	}
	return due
}

type Deps struct {
	Projects  Projects
	Schedules Schedules
	Runs      Runs
	Files     Files
	Metrics   Metrics
	Settings  Settings
	// Periods are those of the installation, for projects without their own.
	Periods Periods
}

type Deleter struct{ d Deps }

func New(d Deps) *Deleter { return &Deleter{d: d} }

func (*Deleter) Name() string { return "runs" }

// batch is how many runs one statement marks or reads.
const batch = 200

// Run marks what is due now and deletes what is marked, until nothing is left.
// A failure ends neither the pass nor another project; the errors come back
// together.
func (d *Deleter) Run(ctx context.Context, now time.Time) (retention.Result, error) {
	done := retention.Result{}
	projects, err := d.d.Projects.List(ctx)
	if err != nil {
		return done, fmt.Errorf("list projects: %w", err)
	}
	var errs []error
	schedules, err := d.d.Schedules.ListWithMaxRuns(ctx)
	if err != nil {
		errs = append(errs, fmt.Errorf("list schedules: %w", err))
	}
	for _, p := range projects {
		of := retention.Result{}
		if err := d.project(ctx, p.ID, schedules, now, of); err != nil {
			errs = append(errs, fmt.Errorf("project %s: %w", p.ID, err))
		}
		for kind, n := range of {
			done[kind] += n
		}
	}
	return done, errors.Join(errs...)
}

// project does one project and keeps what it did, when it did anything.
func (d *Deleter) project(ctx context.Context, projectID string, schedules []*schedule.Schedule, now time.Time, done retention.Result) error {
	setting, last, err := d.d.Settings.RetentionOf(ctx, projectID)
	if err != nil {
		return err
	}
	due := d.d.Periods.of(setting).due(now)
	errs := []error{markAll(func() (int, error) { return d.d.Runs.MarkDue(ctx, projectID, due, batch) })}
	for _, sc := range schedules {
		if sc.ProjectID != projectID {
			continue
		}
		if err := markAll(func() (int, error) { return d.d.Runs.MarkOver(ctx, projectID, sc.ID, sc.MaxRuns, batch) }); err != nil {
			errs = append(errs, fmt.Errorf("schedule %s: %w", sc.ID, err))
		}
	}
	errs = append(errs, d.deleteMarked(ctx, projectID, now, done))
	err = errors.Join(errs...)
	this := Deleted{At: now, Files: done["run_files"], Runs: done["runs"], Failed: err != nil}
	if this.Files+this.Runs > 0 || this.Failed || last != nil && last.Failed {
		err = errors.Join(err, d.d.Settings.SetDeleted(ctx, projectID, this))
	}
	return err
}

func markAll(mark func() (int, error)) error {
	for {
		if n, err := mark(); err != nil || n < batch {
			return err
		}
	}
}

// deleteMarked goes once over every marked run of a project and adds what it
// deleted to done.
func (d *Deleter) deleteMarked(ctx context.Context, projectID string, now time.Time, done retention.Result) error {
	var errs []error
	after := ""
	for {
		marked, err := d.d.Runs.Deleting(ctx, projectID, after, batch)
		if err != nil {
			return errors.Join(append(errs, err)...)
		}
		var whole []string
		for _, r := range marked {
			after = r.ID
			if err := d.d.Files.DeleteRun(ctx, projectID, r.ID); err != nil {
				errs = append(errs, fmt.Errorf("files of run %s: %w", r.ID, err))
				continue
			}
			if r.Deletion == run.DeletionRun {
				whole = append(whole, r.ID)
				continue
			}
			if err := d.d.Runs.FilesDeleted(ctx, projectID, r.ID, now); err != nil {
				errs = append(errs, fmt.Errorf("run %s: %w", r.ID, err))
				continue
			}
			done["run_files"]++
		}
		if len(whole) > 0 {
			errs = append(errs, d.deleteRecords(ctx, projectID, whole, done))
		}
		if len(marked) < batch {
			return errors.Join(errs...)
		}
	}
}

// deleteRecords deletes what is left of runs without files: their metrics, then
// their rows.
func (d *Deleter) deleteRecords(ctx context.Context, projectID string, ids []string, done retention.Result) error {
	if err := d.d.Metrics.PurgeRuns(ctx, projectID, ids); err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if err := d.d.Runs.DeleteRun(ctx, projectID, id); err != nil {
			errs = append(errs, fmt.Errorf("run %s: %w", id, err))
			continue
		}
		done["runs"]++
	}
	return errors.Join(errs...)
}
