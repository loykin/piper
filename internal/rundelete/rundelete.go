// Package rundelete deletes old runs. It chooses the runs that are due and not
// held (plan), and deletes them (Run): two parts, so that what would go can be
// told without deleting. It is given the periods, asks its Records who holds a
// run and its Files to remove what the run wrote, and knows neither services
// nor folders.
package rundelete

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/objectkey"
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
	List(ctx context.Context, projectID string, filter run.RunFilter) (listing.Page[*run.Run], error)
	ListTerminalBefore(ctx context.Context, projectID string, cutoff time.Time) ([]*run.Run, error)
}

type Records interface {
	// HeldRuns are the runs of the project that something still uses.
	HeldRuns(ctx context.Context, projectID string) (map[string]bool, error)
	DeleteRun(ctx context.Context, projectID, runID string) error
}

type Files interface {
	Delete(ctx context.Context, key string) (found bool, err error)
	DeleteRun(ctx context.Context, projectID, runID string) error
}

// Periods count from the end of a run; 0 is never.
type Periods struct {
	Runs  time.Duration // the run with all it has
	Files time.Duration // only its files in the store
}

type Deps struct {
	Projects  Projects
	Schedules Schedules
	Runs      Runs
	Records   Records
	Files     Files
	Periods   Periods
}

type Deleter struct{ d Deps }

func New(d Deps) *Deleter { return &Deleter{d: d} }

func (*Deleter) Name() string { return "runs" }

// plan is what is due in one project.
type plan struct {
	projectID string
	runs      []string // go with all they have
	files     []string // lose their stored files
}

// Run deletes what is due now. A failure ends neither the pass nor the other
// projects; the errors come back together.
func (d *Deleter) Run(ctx context.Context, now time.Time) (retention.Result, error) {
	done := retention.Result{}
	projects, err := d.d.Projects.List(ctx)
	if err != nil {
		return done, fmt.Errorf("list projects: %w", err)
	}
	var errs []error
	for _, p := range projects {
		due, err := d.expired(ctx, p.ID, now)
		if err != nil {
			errs = append(errs, fmt.Errorf("project %s: %w", p.ID, err))
			continue
		}
		errs = append(errs, d.delete(ctx, due, done))
	}
	schedules, err := d.d.Schedules.ListWithMaxRuns(ctx)
	if err != nil {
		return done, errors.Join(append(errs, fmt.Errorf("list schedules: %w", err))...)
	}
	for _, sc := range schedules {
		due, err := d.overflow(ctx, sc)
		if err != nil {
			errs = append(errs, fmt.Errorf("project %s, schedule %s: %w", sc.ProjectID, sc.ID, err))
			continue
		}
		errs = append(errs, d.delete(ctx, due, done))
	}
	return done, errors.Join(errs...)
}

// expired chooses the runs of a project whose period is over.
func (d *Deleter) expired(ctx context.Context, projectID string, now time.Time) (plan, error) {
	due := plan{projectID: projectID}
	p := d.d.Periods
	shortest := p.Runs
	if p.Files > 0 && (shortest <= 0 || p.Files < shortest) {
		shortest = p.Files
	}
	if shortest <= 0 {
		return due, nil
	}
	ended, err := d.d.Runs.ListTerminalBefore(ctx, projectID, now.Add(-shortest))
	if err != nil || len(ended) == 0 {
		return due, err
	}
	held, err := d.d.Records.HeldRuns(ctx, projectID)
	if err != nil {
		return due, err
	}
	for _, r := range ended {
		switch {
		case held[r.ID]:
		case p.Runs > 0 && r.EndedAt.Before(now.Add(-p.Runs)):
			due.runs = append(due.runs, r.ID)
		case p.Files > 0 && r.EndedAt.Before(now.Add(-p.Files)):
			due.files = append(due.files, r.ID)
		}
	}
	return due, nil
}

// scheduleBatch bounds the runs of a schedule one pass looks at beyond those it
// keeps: a limit just set on a schedule with a long history drains over several.
const scheduleBatch = 200

// overflow chooses the runs beyond a schedule's max_runs. The newest that ended
// are kept. A run still going takes no place among them, a held one does.
func (d *Deleter) overflow(ctx context.Context, sc *schedule.Schedule) (plan, error) {
	due := plan{projectID: sc.ProjectID}
	newest, err := d.d.Runs.List(ctx, sc.ProjectID, run.RunFilter{
		ScheduleID: sc.ID,
		Query:      listing.Query{Limit: sc.MaxRuns + scheduleBatch},
	})
	if err != nil {
		return due, err
	}
	kept := 0
	var over []string
	for _, r := range newest.Items {
		if r.EndedAt == nil || r.Status == run.StatusRunning {
			continue
		}
		if kept < sc.MaxRuns {
			kept++
			continue
		}
		over = append(over, r.ID)
	}
	if len(over) == 0 {
		return due, nil
	}
	held, err := d.d.Records.HeldRuns(ctx, sc.ProjectID)
	if err != nil {
		return due, err
	}
	for _, id := range over {
		if !held[id] {
			due.runs = append(due.runs, id)
		}
	}
	return due, nil
}

// delete does what the plan says and adds it to done.
func (d *Deleter) delete(ctx context.Context, due plan, done retention.Result) error {
	var errs []error
	for _, id := range due.runs {
		if err := d.d.Records.DeleteRun(ctx, due.projectID, id); err != nil {
			errs = append(errs, fmt.Errorf("delete run %s: %w", id, err))
			continue
		}
		done["runs"]++
		if err := d.d.Files.DeleteRun(ctx, due.projectID, id); err != nil {
			errs = append(errs, fmt.Errorf("delete files of run %s: %w", id, err))
		}
	}
	for _, id := range due.files {
		found, err := d.d.Files.Delete(ctx, objectkey.Run(due.projectID, id))
		if err != nil {
			errs = append(errs, fmt.Errorf("delete files of run %s: %w", id, err))
		} else if found {
			done["run_files"]++
		}
	}
	return errors.Join(errs...)
}
