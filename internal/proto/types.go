package proto

import "time"

// Task-level status values reported by workers to the master.
// These must match the string literals in queue.go taskStatus constants.
const (
	TaskStatusDone   = "done"
	TaskStatusFailed = "failed"
)

// MergeParams merges step-level params (base) with run-level params (override).
// Run-level params take precedence, allowing runtime hyperparameter injection
// without modifying the pipeline YAML.
func MergeParams(stepParams, runParams map[string]any) map[string]any {
	if len(runParams) == 0 {
		return stepParams
	}
	merged := make(map[string]any, len(stepParams))
	for k, v := range stepParams {
		merged[k] = v
	}
	for k, v := range runParams {
		merged[k] = v
	}
	return merged
}

// BuiltinVars holds system-injected variables that are propagated to every step.
// Add new scheduled/contextual metadata here — each field becomes a PIPER_* env var.
type BuiltinVars struct {
	// ScheduledAt is the logical/scheduled execution time (Airflow-style logical_date /
	// data_interval_start). Set by the scheduler to the exact cron tick time.
	// Nil for ad-hoc/manual runs.
	// Exposed as PIPER_SCHEDULED_AT (RFC3339 UTC).
	ScheduledAt *time.Time `json:"scheduled_at,omitempty"`

	// RunStartedAt is the wall-clock time when the run was actually dispatched.
	// Always set. Subtract ScheduledAt to get scheduling delay.
	// Exposed as PIPER_RUN_STARTED_AT (RFC3339 UTC).
	RunStartedAt *time.Time `json:"run_started_at,omitempty"`

	// DataIntervalEnd is the next scheduled cron time after ScheduledAt
	// (Airflow-style data_interval_end). Set for cron and backfill runs only.
	// Use [ScheduledAt, DataIntervalEnd) to bound the data window being processed.
	// Exposed as PIPER_DATA_INTERVAL_END (RFC3339 UTC).
	DataIntervalEnd *time.Time `json:"data_interval_end,omitempty"`
}

// Task is the unit of work the server delivers to a worker
type Task struct {
	ProjectID string         `json:"project_id"`
	ID        string         `json:"id"`
	RunID     string         `json:"run_id"`
	StepName  string         `json:"step_name"`
	Step      []byte         `json:"step"`     // pipeline.Step JSON
	Pipeline  []byte         `json:"pipeline"` // pipeline.Pipeline JSON
	CreatedAt time.Time      `json:"created_at"`
	Label     string         `json:"label"` // runtime label that should handle this task
	RuntimeID string         `json:"runtime_id,omitempty"`
	Attempt   int            `json:"attempt,omitempty"`
	Vars      BuiltinVars    `json:"vars,omitempty"`
	RunParams map[string]any `json:"run_params,omitempty"` // run-level params; override step-level YAML params
	Env       []string       `json:"env,omitempty"`        // master-resolved execution env, may contain secrets

	// SourceSnapshot is the storage key prefix of the run's template
	// snapshot, which steps with source: local and a path run from. The
	// server derives it from the run's template version; it is never in YAML.
	// Empty for a run started from raw YAML.
	SourceSnapshot string `json:"source_snapshot,omitempty"`

	// Access is how the step reaches the artifact store. The dispatch
	// backend sets it from access.Planner.Step right before Driver.Start;
	// it travels only in the task file, never on argv or in env.
	Access Access `json:"access"`

	// Deadline is the absolute time by which this task must complete, derived
	// from step.options.timeout by the master. Nil/zero means unlimited. The
	// worker enforces this locally (so it can stop the process/container even
	// if the master tunnel is down) in addition to the master's own
	// authoritative enforcement.
	Deadline *time.Time `json:"deadline,omitempty"`
}

// Access is a workload's way into the artifact store
// (docs/design/project-isolation.md §6): a store URL and, for docker and
// k8s, the project token the server's /store accepts. Built only by
// internal/access.
type Access struct {
	StorageURL string `json:"storage_url"`
	Token      string `json:"token,omitempty"`
}

// TaskResult is the result a worker reports back to the server
type TaskResult struct {
	ProjectID string             `json:"project_id,omitempty"`
	TaskID    string             `json:"task_id"`
	RuntimeID string             `json:"runtime_id,omitempty"`
	Status    string             `json:"status"` // done | failed
	Error     string             `json:"error,omitempty"`
	StartedAt time.Time          `json:"started_at"`
	EndedAt   time.Time          `json:"ended_at"`
	Attempt   int                `json:"attempt"`
	Metrics   map[string]float64 `json:"metrics,omitempty"`
}

// RunRequest is used by a client to request a pipeline run
type RunRequest struct {
	PipelineYAML string         `json:"pipeline_yaml"`
	Params       map[string]any `json:"params,omitempty"`
	WorkDir      string         `json:"work_dir,omitempty"`
	OutputDir    string         `json:"output_dir,omitempty"`
	Vars         BuiltinVars    `json:"vars,omitempty"`
}

// RunResponse is the response to a run request
type RunResponse struct {
	RunID string `json:"run_id"`
}
