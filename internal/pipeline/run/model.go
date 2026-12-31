package run

import (
	"time"

	"github.com/loykin/piper/internal/listing"
)

const (
	StatusRunning  = "running"
	StatusSuccess  = "success"
	StatusFailed   = "failed"
	StatusCanceled = "canceled"
)

// Step statuses, the values Step.Status takes. A worker reports done or
// failed (proto.TaskStatusDone, proto.TaskStatusFailed: the same values).
const (
	StepPending  = "pending"
	StepRunning  = "running"
	StepDone     = "done"
	StepFailed   = "failed"
	StepSkipped  = "skipped"
	StepCanceled = "canceled"
)

// Values of Run.Deletion; "" is a whole run.
const (
	DeletionFiles     = "files"      // its files are being deleted
	DeletionFilesDone = "files_done" // only its records are left
	DeletionRun       = "run"        // all of it is being deleted, the row last
)

// Due is what of a run that ended before each time is deleted: all of it, or
// only its files. A zero time is never.
type Due struct{ Runs, Files time.Time }

// DueCount is what a pass would mark: the runs that lose only their files, those
// that go as a whole, and those that are due and held, each under one reason.
type DueCount struct {
	Files int `json:"files"`
	Runs  int `json:"runs"`
	// Oldest is when the oldest of both ended.
	Oldest *time.Time `json:"oldest,omitempty"`
	Kept   struct {
		Keep   int `json:"keep"`
		InUse  int `json:"in_use"`
		Newest int `json:"newest"`
	} `json:"kept"`
}

// Values of what holds a run back from deletion.
const (
	HeldByKeep   = "keep"   // someone marked it
	HeldByUse    = "in_use" // a service or a TensorBoard needs it
	HeldByNewest = "newest" // the last success of its pipeline
)

// Retention is what becomes of a run as things are now: when its files and when
// all of it is deleted, or what holds it. Empty when no period holds for it.
type Retention struct {
	FilesAt *time.Time `json:"files_at,omitempty"`
	RunAt   *time.Time `json:"run_at,omitempty"`
	HeldBy  string     `json:"held_by,omitempty"`
}

// Deleting is a run that has something left to delete.
type Deleting struct {
	ID       string `db:"id"`
	Deletion string `db:"deletion"`
}

type Run struct {
	ID        string `db:"id"`
	ProjectID string `db:"project_id"`
	// Name is what a person calls the run, "" for none. It need not be unique
	// and no step receives it.
	Name         string `db:"name"`
	ScheduleID   string `db:"schedule_id"`
	Experiment   string `db:"experiment"`
	PipelineName string `db:"pipeline_name"`
	// PipelineVersion is the number of the template version the run started
	// from, or the metadata.version the author wrote in a raw-YAML run; 0
	// when there is neither. Fixed at start: the version may be deleted.
	PipelineVersion int        `db:"pipeline_version"`
	Status          string     `db:"status"`
	StartedAt       time.Time  `db:"started_at"`
	EndedAt         *time.Time `db:"ended_at"`
	ScheduledAt     *time.Time `db:"scheduled_at"`
	// DataIntervalEnd is proto.BuiltinVars.DataIntervalEnd, fixed at start:
	// the schedule it came from may change.
	DataIntervalEnd *time.Time `db:"data_interval_end"`
	PipelineYAML    string     `db:"pipeline_yaml"`
	ParamsJSON      string     `db:"params_json"`
	CreatedBy       string     `db:"created_by"`
	// TemplateVersionID is the pipeline template version the run started
	// from; empty for a raw-YAML run. Not a foreign key: the run keeps its
	// YAML after the version is deleted, but Rerun, Retry and recovery need
	// the version for its source snapshot.
	TemplateVersionID string `db:"template_version_id"`
	// Keep is a person's mark: retention deletes neither the run nor its files.
	Keep bool `db:"keep"`
	// Deletion is how far the deletion of the run is, one of Deletion*; it only
	// moves forward, and internal/rundelete alone moves it. FilesDeletedAt is when
	// its files were gone.
	Deletion       string     `db:"deletion"`
	FilesDeletedAt *time.Time `db:"files_deleted_at"`
	// ScheduleName is read with the run; "" when its schedule is gone.
	ScheduleName string `db:"schedule_name"`
}

type Step struct {
	ProjectID string     `db:"project_id"`
	RunID     string     `db:"run_id"`
	StepName  string     `db:"step_name"`
	Status    string     `db:"status"`
	StartedAt *time.Time `db:"started_at"`
	EndedAt   *time.Time `db:"ended_at"`
	Error     string     `db:"error"`
	Attempts  int        `db:"attempts"`
}

type RunFilter struct {
	Experiment   string
	PipelineName string
	ScheduleID   string
	Status       string
	listing.Query
}

// ExperimentSummary is the server-side aggregate shown by the experiments
// list. Keeping this in the run domain lets repositories perform GROUP BY
// and pagination instead of shipping every run to Home/the browser.
type ExperimentSummary struct {
	Name    string `db:"name"`
	Runs    int    `db:"runs"`
	Success int    `db:"success"`
	Failed  int    `db:"failed"`
	Running int    `db:"running"`
	Latest  string `db:"latest"`
}

// PipelineSummary is a pipeline that has runs, and the last start of one.
type PipelineSummary struct {
	Name   string `db:"name"`
	Latest string `db:"latest"`
}

type ExperimentFilter struct {
	PipelineName string
	listing.Query
}

// StepArtifacts is one step's artifacts (GET /runs/{id}/artifacts).
type StepArtifacts struct {
	Step      string          `json:"step"`
	Artifacts []ArtifactEntry `json:"artifacts"`
}

// ArtifactEntry is one named artifact of a step and its files.
type ArtifactEntry struct {
	Name  string         `json:"name"`
	Files []ArtifactFile `json:"files"`
}

// ArtifactFile is one file of an artifact.
type ArtifactFile struct {
	Path       string    `json:"path"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
}
