package notebook

import (
	"time"

	"gopkg.in/yaml.v3"
)

const (
	StatusProvisioning = "provisioning" // volume being allocated
	StatusStarting     = "starting"     // process/pod starting up; env install may be running
	StatusRunning      = "running"
	StatusStopping     = "stopping" // stop requested, waiting for process exit
	StatusStopped      = "stopped"
	StatusFailed       = "failed"
)

// NotebookServer represents a running (or stopped) Jupyter notebook server.
// Each server is backed by a NotebookVolume that persists independently.
type NotebookServer struct {
	ProjectID string `db:"project_id"`
	Name      string `db:"name"`
	Status    string `db:"status"`
	Env       string `db:"env"`
	Endpoint  string `db:"endpoint"`
	PID       int    `db:"pid"`
	WorkDir   string `db:"work_dir"`
	Token     string `db:"token"`
	RuntimeID string `db:"runtime_id"`
	VolumeID  string `db:"volume_id"`
	// Reason is the driver-reported cause of the current status (set when it
	// failed); every status write replaces it, so it never outlives its status.
	Reason    string    `db:"reason"`
	YAML      string    `db:"yaml"`
	CreatedBy string    `db:"created_by"`
	CreatedAt time.Time `db:"created_at"`
	// StartedAt is when the current run began (create or restart); the
	// history row written when that run ends uses it as deployed_at.
	StartedAt time.Time `db:"started_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

// NotebookServerResponse is the REST-facing (wire) representation of a
// NotebookServer. It deliberately excludes two fields the storage model
// carries:
//
//   - Token: a live Jupyter connection secret. It must never leave Piper in
//     any REST/MCP response, log line, or audit event (see docs/design/jupyter-mcp-execution.md §3.1/§7,
//     "the Jupyter access token is a Piper-internal secret").
//   - PID: an internal OS process identifier with no product use — the
//     frontend type (frontend/src/features/notebooks/types.ts) declares it
//     but never renders it, and it was never part of the documented
//     `NotebookServer` OpenAPI schema (docs/reference/openapi.yaml) to begin with.
//
// Endpoint and WorkDir are kept: the existing Notebook detail UI
// (frontend/src/features/notebooks/components/NotebookDetailPanel.tsx) and
// the notebook list columns display them today for the project
// member/admin managing that notebook server, and both are already part of
// the documented OpenAPI schema. This is a REST-only decision — a future
// MCP public model (docs/design/jupyter-mcp-execution.md §4.2/§8.3) is a separate, stricter DTO for
// external AI clients and must not reuse this type.
//
// Every REST handler that returns a NotebookServer (or a slice of them)
// MUST map through NewNotebookServerResponse / NewNotebookServerResponses
// rather than serializing *NotebookServer directly — see internal/notebook/handler.go.
type NotebookServerResponse struct {
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Env       string `json:"env"`
	Endpoint  string `json:"endpoint"`
	WorkDir   string `json:"work_dir"`
	RuntimeID string `json:"runtime_id"`
	VolumeID  string `json:"volume_id"`
	Reason    string `json:"reason"`
	// Image is read from YAML, the one place it is stored.
	Image     string    `json:"image"`
	YAML      string    `json:"yaml"`
	CreatedBy string    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// NewNotebookServerResponse maps a storage NotebookServer to its public
// wire representation. Returns nil for a nil input so handlers can pass
// through repository lookups (which may return nil, nil for "not found")
// without an extra nil check.
func NewNotebookServerResponse(nb *NotebookServer) *NotebookServerResponse {
	if nb == nil {
		return nil
	}
	return &NotebookServerResponse{
		ProjectID: nb.ProjectID,
		Name:      nb.Name,
		Status:    nb.Status,
		Env:       nb.Env,
		Endpoint:  nb.Endpoint,
		WorkDir:   nb.WorkDir,
		RuntimeID: nb.RuntimeID,
		VolumeID:  nb.VolumeID,
		Reason:    nb.Reason,
		Image:     ManifestImage(nb.YAML),
		YAML:      nb.YAML,
		CreatedBy: nb.CreatedBy,
		CreatedAt: nb.CreatedAt,
		UpdatedAt: nb.UpdatedAt,
	}
}

// NewNotebookServerResponses maps a slice of storage NotebookServer records
// to their public wire representation, preserving order. Returns an empty
// (non-nil) slice for an empty/nil input so list endpoints keep returning
// `[]` rather than `null`.
func NewNotebookServerResponses(nbs []*NotebookServer) []*NotebookServerResponse {
	out := make([]*NotebookServerResponse, 0, len(nbs))
	for _, nb := range nbs {
		out = append(out, NewNotebookServerResponse(nb))
	}
	return out
}

// NotebookHistory is an immutable record of one finished notebook run: from
// create or restart (DeployedAt) until it stopped or failed (StoppedAt).
// Token is deliberately omitted — it is a live connection secret, not history.
type NotebookHistory struct {
	ID         int       `db:"id"`
	ProjectID  string    `db:"project_id"`
	Name       string    `db:"name"`
	Status     string    `db:"status"`
	Env        string    `db:"env"`
	Endpoint   string    `db:"endpoint"`
	PID        int       `db:"pid"`
	WorkDir    string    `db:"work_dir"`
	RuntimeID  string    `db:"runtime_id"`
	VolumeID   string    `db:"volume_id"`
	Reason     string    `db:"reason"`
	YAML       string    `db:"yaml"`
	CreatedBy  string    `db:"created_by"`
	DeployedAt time.Time `db:"deployed_at"`
	StoppedAt  time.Time `db:"stopped_at"`
}

// NotebookHistoryResponse is the API shape of a finished notebook run.
// Every handler that returns history maps through
// NewNotebookHistoryResponses rather than serializing NotebookHistory.
type NotebookHistoryResponse struct {
	ID        int    `json:"id"`
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Env       string `json:"env"`
	Endpoint  string `json:"endpoint"`
	PID       int    `json:"pid"`
	WorkDir   string `json:"work_dir"`
	RuntimeID string `json:"runtime_id"`
	VolumeID  string `json:"volume_id"`
	Reason    string `json:"reason"`
	// Image is read from YAML, the one place it is stored.
	Image      string    `json:"image"`
	YAML       string    `json:"yaml"`
	CreatedBy  string    `json:"created_by,omitempty"`
	DeployedAt time.Time `json:"deployed_at"`
	StoppedAt  time.Time `json:"stopped_at"`
}

// NewNotebookHistoryResponses maps history records to their wire
// representation; never nil.
func NewNotebookHistoryResponses(history []*NotebookHistory) []NotebookHistoryResponse {
	out := make([]NotebookHistoryResponse, 0, len(history))
	for _, h := range history {
		out = append(out, NotebookHistoryResponse{
			ID:         h.ID,
			ProjectID:  h.ProjectID,
			Name:       h.Name,
			Status:     h.Status,
			Env:        h.Env,
			Endpoint:   h.Endpoint,
			PID:        h.PID,
			WorkDir:    h.WorkDir,
			RuntimeID:  h.RuntimeID,
			VolumeID:   h.VolumeID,
			Reason:     h.Reason,
			Image:      ManifestImage(h.YAML),
			YAML:       h.YAML,
			CreatedBy:  h.CreatedBy,
			DeployedAt: h.DeployedAt,
			StoppedAt:  h.StoppedAt,
		})
	}
	return out
}

// CreateRequest is the body of POST /notebooks; VolumeID reuses an
// existing volume.
type CreateRequest struct {
	YAML     string `json:"yaml"`
	VolumeID string `json:"volume_id"`
}

// ManifestImage returns the container image a stored Notebook manifest names
// (empty for baremetal or an unreadable manifest). Responses derive the image
// from the manifest instead of keeping a second copy on the record.
func ManifestImage(yamlStr string) string {
	var spec Notebook
	if err := yaml.Unmarshal([]byte(yamlStr), &spec); err != nil {
		return ""
	}
	if d := spec.Spec.Driver.Docker; d != nil && d.Image != "" {
		return d.Image
	}
	if k := spec.Spec.Driver.K8s; k != nil {
		return k.Image
	}
	return ""
}
