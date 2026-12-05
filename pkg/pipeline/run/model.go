package run

import (
	"time"

	"github.com/loykin/piper/internal/redact"
	"gopkg.in/yaml.v3"
)

const (
	StatusRunning   = "running"
	StatusScheduled = "scheduled"
	StatusSuccess   = "success"
	StatusFailed    = "failed"
	StatusCanceled  = "canceled"
)

type Run struct {
	ID              string     `json:"id"                        db:"id"`
	ProjectID       string     `json:"project_id"                db:"project_id"`
	ScheduleID      string     `json:"schedule_id,omitempty"     db:"schedule_id"`
	Experiment      string     `json:"experiment,omitempty"      db:"experiment"`
	PipelineName    string     `json:"pipeline_name"             db:"pipeline_name"`
	PipelineVersion int        `json:"pipeline_version,omitempty" db:"-"`
	Status          string     `json:"status"                    db:"status"`
	StartedAt       time.Time  `json:"started_at"                db:"started_at"`
	EndedAt         *time.Time `json:"ended_at,omitempty"        db:"ended_at"`
	ScheduledAt     *time.Time `json:"scheduled_at,omitempty"    db:"scheduled_at"`
	PipelineYAML    string     `json:"pipeline_yaml,omitempty"   db:"pipeline_yaml"`
	ParamsJSON      string     `json:"params_json,omitempty"     db:"params_json"`
	CreatedBy       string     `json:"created_by,omitempty"      db:"created_by"`
	// TemplateVersionID is the pipeline template version the run started
	// from; empty for a raw-YAML run. Not a foreign key: the run keeps its
	// YAML after the version is deleted, but Rerun, Retry and recovery need
	// the version for its source snapshot.
	TemplateVersionID string `json:"template_version_id,omitempty" db:"template_version_id"`
	// StorageBackend is the storage-identity (see storageIdentity() in
	// settings.go) that was live when this run's artifacts were written. It
	// is diagnostic metadata only — never exposed through the REST API —
	// used to tell "artifacts legitimately absent" apart from "artifacts
	// unreachable because the storage backend changed since this run's data
	// was written" on the artifact read paths. Empty means unknown/predates
	// this field and must never be treated as a mismatch.
	StorageBackend string `json:"-" db:"storage_backend"`
}

// VersionFromYAML extracts metadata.version from the stored pipeline YAML.
// Returns 0 if absent or parsing fails.
func (r *Run) VersionFromYAML() int {
	var doc struct {
		Metadata struct {
			Version int `yaml:"version"`
		} `yaml:"metadata"`
	}
	if err := yaml.Unmarshal([]byte(r.PipelineYAML), &doc); err != nil {
		return 0
	}
	return doc.Metadata.Version
}

type Step struct {
	ProjectID string     `json:"project_id"          db:"project_id"`
	RunID     string     `json:"run_id"              db:"run_id"`
	StepName  string     `json:"step_name"           db:"step_name"`
	Status    string     `json:"status"              db:"status"`
	StartedAt *time.Time `json:"started_at,omitempty" db:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"   db:"ended_at"`
	Error     string     `json:"error,omitempty"      db:"error"`
	Attempts  int        `json:"attempts"             db:"attempts"`
}

// Redact returns a copy of the Run with sensitive fields masked.
func (r *Run) Redact() *Run {
	if r == nil {
		return nil
	}
	cp := *r
	cp.PipelineYAML = redact.String(cp.PipelineYAML)
	cp.ParamsJSON = redact.String(cp.ParamsJSON)
	return &cp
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
	Name    string `json:"name" db:"name"`
	Runs    int    `json:"runs" db:"runs"`
	Success int    `json:"success" db:"success"`
	Failed  int    `json:"failed" db:"failed"`
	Running int    `json:"running" db:"running"`
	Latest  string `json:"latest" db:"latest"`
}

type ExperimentFilter struct {
	Name         string
	PipelineName string
	Limit        int
	Offset       int
}
