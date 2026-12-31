package rundelete

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/settings"
)

// Setting is what a project says about its runs, in days after their end: nil
// follows the installation, 0 is never.
type Setting struct {
	FilesDays *int       `json:"files_days"`
	RunDays   *int       `json:"run_days"`
	UpdatedBy string     `json:"updated_by,omitempty"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

// maxDays is a hundred years.
const maxDays = 36500

// ErrInvalid refuses a setting; its message is for the user.
var ErrInvalid = errors.New("invalid retention")

func (s Setting) check() error {
	for _, days := range []*int{s.FilesDays, s.RunDays} {
		if days != nil && (*days < 0 || *days > maxDays) {
			return fmt.Errorf("%w: days must be between 0 (never) and %d", ErrInvalid, maxDays)
		}
	}
	if s.FilesDays != nil && s.RunDays != nil && *s.RunDays > 0 && *s.FilesDays > *s.RunDays {
		return fmt.Errorf("%w: files cannot be kept longer (%d days) than their run (%d days)", ErrInvalid, *s.FilesDays, *s.RunDays)
	}
	return nil
}

// of is the periods that hold for a project: its own, or those of the installation.
func (p Periods) of(s Setting) Periods {
	day := func(own *int, installation time.Duration) time.Duration {
		if own == nil {
			return installation
		}
		return time.Duration(*own) * 24 * time.Hour
	}
	return Periods{Runs: day(s.RunDays, p.Runs), Files: day(s.FilesDays, p.Files)}
}

// Deleted is the last pass that deleted something of a project or failed.
type Deleted struct {
	At    time.Time `json:"at"`
	Files int64     `json:"files"`
	Runs  int64     `json:"runs"`
	// Failed: something due is still there. The next pass tries it again, and
	// the log says why.
	Failed bool `json:"failed"`
}

// Settings keeps one row for each project.
type Settings interface {
	// RetentionOf returns an empty setting and no pass for a project without a row.
	RetentionOf(ctx context.Context, projectID string) (Setting, *Deleted, error)
	SetRetention(ctx context.Context, projectID string, s Setting) error
	SetDeleted(ctx context.Context, projectID string, d Deleted) error
	// OwnRetention counts the projects that do not follow the installation.
	OwnRetention(ctx context.Context) (int64, error)
}

// Retention is what holds for a project. The periods of the installation are in
// seconds, 0 for never.
type Retention struct {
	Setting
	Installation struct {
		FilesSeconds int64 `json:"files_seconds"`
		RunSeconds   int64 `json:"run_seconds"`
	} `json:"installation"`
	LastDeleted *Deleted `json:"last_deleted,omitempty"`
}

func (d *Deleter) Get(ctx context.Context, projectID string) (Retention, error) {
	setting, last, err := d.d.Settings.RetentionOf(ctx, projectID)
	out := Retention{Setting: setting, LastDeleted: last}
	out.Installation.FilesSeconds = int64(d.d.Periods.Files.Seconds())
	out.Installation.RunSeconds = int64(d.d.Periods.Runs.Seconds())
	return out, err
}

func (d *Deleter) Set(ctx context.Context, projectID string, s Setting) error {
	if err := s.check(); err != nil {
		return err
	}
	return d.d.Settings.SetRetention(ctx, projectID, s)
}

// Preview is what the next pass would mark with the periods of s.
func (d *Deleter) Preview(ctx context.Context, projectID string, s Setting, now time.Time) (run.DueCount, error) {
	if err := s.check(); err != nil {
		return run.DueCount{}, err
	}
	return d.d.Runs.CountDue(ctx, projectID, d.d.Periods.of(s).due(now))
}

// Of tells when a run is deleted as things are now, for its page.
func (d *Deleter) Of(ctx context.Context, r *run.Run) (run.Retention, error) {
	var out run.Retention
	if r.EndedAt == nil || r.Status == run.StatusRunning || r.Deletion == run.DeletionRun {
		return out, nil
	}
	setting, _, err := d.d.Settings.RetentionOf(ctx, r.ProjectID)
	if err != nil {
		return out, err
	}
	periods := d.d.Periods.of(setting)
	if periods == (Periods{}) {
		return out, nil
	}
	if out.HeldBy, err = d.d.Runs.HeldBy(ctx, r.ProjectID, r.ID); err != nil || out.HeldBy != "" {
		return out, err
	}
	if periods.Runs > 0 {
		at := r.EndedAt.Add(periods.Runs)
		out.RunAt = &at
	}
	if r.Deletion == "" && periods.Files > 0 && (periods.Runs == 0 || periods.Files < periods.Runs) {
		at := r.EndedAt.Add(periods.Files)
		out.FilesAt = &at
	}
	return out, nil
}

// Describe tells how many projects have periods of their own, since those of the
// installation do not count there.
func (d *Deleter) Describe(ctx context.Context) []settings.Item {
	const label = "Projects With Their Own Periods"
	n, err := d.d.Settings.OwnRetention(ctx)
	if err != nil {
		return []settings.Item{settings.Text(label, "Unknown")}
	}
	return []settings.Item{settings.Number(label, n)}
}
