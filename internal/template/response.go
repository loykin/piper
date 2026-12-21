package template

import (
	"time"

	"github.com/loykin/piper/internal/redact"
)

// The template domain's HTTP request and response bodies. A response is
// built only by its constructor; handlers never serialize Template itself.

// TemplateResponse is the API shape of a pipeline template version: its
// YAML redacted like every YAML in a response.
type TemplateResponse struct {
	ID          string    `json:"id"`
	ProjectID   string    `json:"project_id"`
	Name        string    `json:"name"`
	Version     int       `json:"version"`
	Description string    `json:"description"`
	Tags        []string  `json:"tags"`
	YAML        string    `json:"yaml"`
	SnapshotID  string    `json:"snapshot_id"`
	VolumeID    string    `json:"volume_id"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// NewTemplateResponse builds the API shape of t.
func NewTemplateResponse(t *Template) TemplateResponse {
	tags := t.Tags
	if tags == nil {
		tags = []string{}
	}
	return TemplateResponse{
		ID:          t.ID,
		ProjectID:   t.ProjectID,
		Name:        t.Name,
		Version:     t.Version,
		Description: t.Description,
		Tags:        tags,
		YAML:        redact.String(t.YAML),
		SnapshotID:  t.SnapshotID,
		VolumeID:    t.VolumeID,
		CreatedAt:   t.CreatedAt,
		UpdatedAt:   t.UpdatedAt,
	}
}

// NewTemplateResponses builds the API shape of each version; never nil.
func NewTemplateResponses(templates []*Template) []TemplateResponse {
	out := make([]TemplateResponse, 0, len(templates))
	for _, t := range templates {
		out = append(out, NewTemplateResponse(t))
	}
	return out
}

// SubmitRequest is the body of POST /pipeline-templates.
type SubmitRequest struct {
	YAML     string `json:"yaml"`
	VolumeID string `json:"volume_id"`
}

// RunRequest is the optional body of POST /pipeline-templates/{id}/run.
type RunRequest struct {
	Params map[string]any `json:"params,omitempty"`
}

// SweepTrial is one parameter combination in a sweep.
type SweepTrial struct {
	Params map[string]any `json:"params"`
}

// SweepRequest is the body of POST /pipeline-templates/{id}/sweep.
type SweepRequest struct {
	Experiment string       `json:"experiment"`
	Runs       []SweepTrial `json:"runs"`
}

// SweepResponse names the experiment and the runs POST
// /pipeline-templates/{id}/sweep started, one per trial in request order.
type SweepResponse struct {
	Experiment string   `json:"experiment"`
	RunIDs     []string `json:"run_ids"`
}

// DeployRequest is the body of POST /pipeline-templates/{id}/deploy.
type DeployRequest struct {
	Cron    string         `json:"cron"`
	Enabled bool           `json:"enabled"`
	MaxRuns int            `json:"max_runs,omitempty"`
	Params  map[string]any `json:"params,omitempty"`
}
