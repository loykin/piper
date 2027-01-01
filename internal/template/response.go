package template

import (
	"github.com/loykin/piper/internal/proto"
	"time"
)

// The template domain's HTTP request and response bodies. A response is
// built only by its constructor; handlers never serialize Template itself.

// TemplateResponse is the API shape of a pipeline template version: its
// YAML as stored, like every definition in a response.
type TemplateResponse struct {
	ID          string   `json:"id"`
	ProjectID   string   `json:"project_id"`
	Name        string   `json:"name"`
	Version     int      `json:"version"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	YAML        string   `json:"yaml,omitempty"`
	VolumeID    string   `json:"volume_id"`
	CreatedBy   string   `json:"created_by,omitempty"`
	ClientID    string   `json:"client_id,omitempty"`
	// Versions is how many versions the name has; only in a list.
	Versions int `json:"versions,omitempty"`
	// PersonVersionID is the last version a person saved before this one of an
	// agent; only in GET /pipeline-templates/{id}.
	PersonVersionID string    `json:"person_version_id,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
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
		YAML:        t.YAML,
		VolumeID:    t.VolumeID,
		CreatedBy:   t.CreatedBy,
		ClientID:    t.ClientID,
		Versions:    t.Versions,
		CreatedAt:   t.CreatedAt,
		UpdatedAt:   t.UpdatedAt,
	}
}

// NewTemplateResponses builds the API shape of each version of a
// list, without its YAML, which GET /pipeline-templates/{id} answers; never nil.
func NewTemplateResponses(templates []*Template) []TemplateResponse {
	out := make([]TemplateResponse, 0, len(templates))
	for _, t := range templates {
		row := NewTemplateResponse(t)
		row.YAML = ""
		out = append(out, row)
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
	Name   string       `json:"name,omitempty"`
	Params proto.Params `json:"params,omitempty"`
}

// MaxSweepRuns is the most runs one sweep starts, so that a mistyped value
// list does not fill the queue.
const MaxSweepRuns = 100

// SweepTrial is one run of a sweep: its parameters and what to call it.
type SweepTrial struct {
	Name   string       `json:"name,omitempty"`
	Params proto.Params `json:"params"`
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
	Cron    string       `json:"cron"`
	Enabled bool         `json:"enabled"`
	MaxRuns int          `json:"max_runs,omitempty"`
	Params  proto.Params `json:"params,omitempty"`
}
