package schedule

import (
	"github.com/loykin/piper/internal/proto"
	"time"
)

// The schedule domain's HTTP request and response bodies. A response is
// built only by its constructor, which decides the wire shape;
// handlers never serialize Schedule itself.

// ScheduleResponse is the API shape of a schedule: its pipeline YAML and
// params as stored.
type ScheduleResponse struct {
	ID                string     `json:"id"`
	ProjectID         string     `json:"project_id"`
	Name              string     `json:"name"`
	PipelineYAML      string     `json:"pipeline_yaml,omitempty"`
	TemplateVersionID string     `json:"template_version_id,omitempty"`
	TemplateName      string     `json:"template_name,omitempty"`
	TemplateVersion   int        `json:"template_version,omitempty"`
	ScheduleType      string     `json:"schedule_type"`
	CronExpr          string     `json:"cron_expr,omitempty"`
	Enabled           bool       `json:"enabled"`
	MaxRuns           int        `json:"max_runs"`
	LastRunAt         *time.Time `json:"last_run_at,omitempty"`
	NextRunAt         time.Time  `json:"next_run_at"`
	ParamsJSON        string     `json:"params_json,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

// NewScheduleResponse builds the API shape of s.
func NewScheduleResponse(s *Schedule) ScheduleResponse {
	return ScheduleResponse{
		ID:                s.ID,
		ProjectID:         s.ProjectID,
		Name:              s.Name,
		PipelineYAML:      s.PipelineYAML,
		TemplateVersionID: s.VersionID,
		TemplateName:      s.TemplateName,
		TemplateVersion:   s.TemplateVersion,
		ScheduleType:      s.ScheduleType,
		CronExpr:          s.CronExpr,
		Enabled:           s.Enabled,
		MaxRuns:           s.MaxRuns,
		LastRunAt:         s.LastRunAt,
		NextRunAt:         s.NextRunAt,
		ParamsJSON:        s.ParamsJSON,
		CreatedAt:         s.CreatedAt,
		UpdatedAt:         s.UpdatedAt,
	}
}

// NewScheduleResponses builds the API shape of each schedule of a list,
// without its YAML, which GET /schedules/{id} answers; never nil.
func NewScheduleResponses(schedules []*Schedule) []ScheduleResponse {
	out := make([]ScheduleResponse, 0, len(schedules))
	for _, s := range schedules {
		row := NewScheduleResponse(s)
		row.PipelineYAML = ""
		out = append(out, row)
	}
	return out
}

// CreateRequest is the body of POST /schedules.
type CreateRequest struct {
	Name    string       `json:"name"`
	YAML    string       `json:"yaml"`
	Type    string       `json:"type"` // immediate | once | cron
	Cron    string       `json:"cron"`
	RunAt   *time.Time   `json:"run_at,omitempty"`
	MaxRuns int          `json:"max_runs,omitempty"`
	Params  proto.Params `json:"params,omitempty"`
}

// CreatedResponse names the schedule POST /schedules created.
type CreatedResponse struct {
	ScheduleID string `json:"schedule_id"`
}

// PatchRequest is the body of PATCH /schedules/{id}; a nil field is left
// unchanged.
type PatchRequest struct {
	Enabled *bool `json:"enabled"`
	MaxRuns *int  `json:"max_runs"`
}

// NextRunsResponse is the body of GET /schedules/next-runs: when a cron
// expression fires next, soonest first.
type NextRunsResponse struct {
	NextRuns []time.Time `json:"next_runs"`
}

// BackfillRequest is the body of POST /schedules/{id}/backfill.
type BackfillRequest struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// BackfillResponse lists the runs a backfill created.
type BackfillResponse struct {
	RunIDs []string `json:"run_ids"`
}
