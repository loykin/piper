package run

import "time"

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

type Run struct {
	ID           string `db:"id"`
	ProjectID    string `db:"project_id"`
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
	// MetricStep/MetricKey/MetricOrder enable metric-sorted listing.
	// Order is "asc" or "desc" (default "desc").
	MetricStep  string
	MetricKey   string
	MetricOrder string
	// Limit caps the number of rows returned. 0 = no limit (return everything
	// matching the filter). Offset is only meaningful when Limit > 0.
	Limit  int
	Offset int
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

type ExperimentFilter struct {
	Name         string
	PipelineName string
	Limit        int
	Offset       int
}

// StepArtifacts is one step's artifacts (GET /runs/{id}/artifacts).
type StepArtifacts struct {
	Step      string          `json:"step"`
	Artifacts []ArtifactEntry `json:"artifacts"`
}

// ArtifactEntry is one named artifact of a step and its files.
type ArtifactEntry struct {
	Name string `json:"name"`
	// Type is the viewer hint the pipeline YAML declares for the output.
	Type  string         `json:"type,omitempty"`
	Files []ArtifactFile `json:"files"`
}

// ArtifactFile is one file of an artifact.
type ArtifactFile struct {
	Path       string    `json:"path"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
}
