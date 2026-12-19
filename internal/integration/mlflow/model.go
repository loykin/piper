// Package mlflow implements the connection/credential/schema foundation for
// exporting Piper Pipeline runs (and, in a later phase, Notebook executions)
// to an external MLflow Tracking Server. See docs/design/mlflow-tracking-adapter.md
// (design doc) section 5 (connection/credential), 6 (ID mapping), and 12
// (package boundaries) for the full design.
//
// This file only defines the domain model. The exporter, dispatcher, outbox
// delivery logic, REST handlers, and UI are out of scope for this phase —
// see repository.go for the (interface-only) persistence contract and
// client.go for the (skeleton) MLflow Tracking REST client.
package mlflow

import "time"

// ArtifactMode selects how Piper artifacts are represented in MLflow. v1
// only supports Reference; MirrorSelected/MirrorAll are reserved for a
// later phase (design doc section 8).
type ArtifactMode string

const (
	// ArtifactModeReference is the only mode supported in v1: Piper artifact
	// store stays authoritative and MLflow only receives a small JSON
	// manifest + link (design doc section 8.1).
	ArtifactModeReference ArtifactMode = "reference"
	// ArtifactModeMirrorSelected is reserved for a future phase (design doc
	// section 8.3) — copying explicitly selected artifacts into MLflow's own
	// artifact store for Model Registry registration.
	ArtifactModeMirrorSelected ArtifactMode = "mirror_selected"
	// ArtifactModeMirrorAll is reserved and intentionally never implemented
	// as a default (design doc section 8.2 explains why mirroring
	// everything is rejected).
	ArtifactModeMirrorAll ArtifactMode = "mirror_all"
)

// SourceType identifies what kind of Piper resource an MLflowRunLink maps to.
type SourceType string

const (
	SourceTypePipeline          SourceType = "pipeline"
	SourceTypeNotebookExecution SourceType = "notebook_execution"
)

// SyncStatus is the reconciliation state of a single MLflowRunLink (design
// doc section 6.2).
type SyncStatus string

const (
	SyncStatusPending  SyncStatus = "pending"
	SyncStatusSyncing  SyncStatus = "syncing"
	SyncStatusSynced   SyncStatus = "synced"
	SyncStatusDegraded SyncStatus = "degraded"
	SyncStatusDisabled SyncStatus = "disabled"
)

// MLflowIntegration is a project-scoped connection to an external MLflow
// Tracking Server (design doc section 5.1). Connections are DB resources,
// not server YAML config — a project admin creates them at runtime.
//
// v1 allows at most one Default=true integration per project; repositories
// must enforce this (see repository.go's Repository.CreateIntegration /
// UpdateIntegration doc comments).
type MLflowIntegration struct {
	ID                 string    `db:"id"`
	ProjectID          string    `db:"project_id"`
	Name               string    `db:"name"`
	TrackingURI        string    `db:"tracking_uri"`
	CredentialRef      string    `db:"credential_ref"`
	Enabled            bool      `db:"enabled"`
	Default            bool      `db:"is_default"`
	ExportPipelines    bool      `db:"export_pipelines"`
	ExperimentTemplate string    `db:"experiment_template"`
	ArtifactMode       string    `db:"artifact_mode"`
	CreatedBy          string    `db:"created_by"`
	CreatedAt          time.Time `db:"created_at"`
	UpdatedAt          time.Time `db:"updated_at"`
	// DeletedAt is set by DeleteIntegration instead of removing the row
	// outright (design doc section 11.1: deleting an integration must
	// preserve its experiment/run mapping history, and both mapping tables'
	// FK reference mlflow_integrations — hard-deleting the row would cascade
	// and erase that history). A deleted integration is inert: dispatchers
	// must treat it as disabled regardless of the Enabled flag's stored
	// value. GetIntegration (primary-key lookup) still returns a deleted
	// row, since mapping records need to resolve their owning integration's
	// identity/name regardless of its deletion status; ListIntegrations and
	// GetIntegrationByName exclude deleted rows.
	DeletedAt *time.Time `db:"deleted_at"`
}

// IsDeleted reports whether this integration has been soft-deleted.
func (m *MLflowIntegration) IsDeleted() bool {
	return m != nil && m.DeletedAt != nil
}

// DefaultExperimentTemplate is the template used when ExperimentTemplate is
// empty (design doc section 5.1): "piper/{project_id}/{experiment_or_pipeline}".
const DefaultExperimentTemplate = "piper/{project_id}/{experiment_or_pipeline}"

// Validate checks the structural invariants this package is responsible for
// at write time (design doc section 5.3's SSRF boundary plus the basic
// required-field/enum checks). It does not check credential existence/kind —
// that requires the credential.Store dependency the future service layer
// will inject; this is the "at minimum, validate at model/repository write
// time" floor called out for this phase.
func (m *MLflowIntegration) Validate(policy SSRFPolicy) error {
	return validateIntegration(m, policy)
}

// MLflowExperimentLink maps a Piper "group" (an Experiment name or, absent
// that, a pipeline name) to an MLflow experiment, scoped to one integration
// (design doc section 6.1). Unique key: (IntegrationID, ProjectID,
// PiperGroupKey).
type MLflowExperimentLink struct {
	IntegrationID      string    `db:"integration_id"`
	ProjectID          string    `db:"project_id"`
	PiperGroupKey      string    `db:"piper_group_key"`
	MLflowExperimentID string    `db:"mlflow_experiment_id"`
	MLflowName         string    `db:"mlflow_name"`
	CreatedAt          time.Time `db:"created_at"`
	UpdatedAt          time.Time `db:"updated_at"`
}

// MLflowRunLink maps a single Piper pipeline run or notebook execution to a
// single MLflow run, scoped to one integration (design doc section 6.2).
// Unique key: (IntegrationID, ProjectID, SourceType, SourceID).
type MLflowRunLink struct {
	IntegrationID      string     `db:"integration_id"`
	ProjectID          string     `db:"project_id"`
	SourceType         string     `db:"source_type"`
	SourceID           string     `db:"source_id"`
	MLflowExperimentID string     `db:"mlflow_experiment_id"`
	MLflowRunID        string     `db:"mlflow_run_id"`
	MLflowRunURL       string     `db:"mlflow_run_url"`
	SyncStatus         string     `db:"sync_status"`
	LastSequence       int64      `db:"last_sequence"`
	LastErrorCode      string     `db:"last_error_code"`
	LastErrorMessage   string     `db:"last_error_message"`
	LastSyncedAt       *time.Time `db:"last_synced_at"`
	CreatedAt          time.Time  `db:"created_at"`
	UpdatedAt          time.Time  `db:"updated_at"`
}
