package run

import (
	"time"

	"github.com/loykin/piper/internal/redact"
	"github.com/loykin/piper/internal/statsstore"
)

// The types in this file are the run domain's HTTP request and response
// bodies. Each response is built by its constructor, the one place its wire
// shape and redaction are decided; handlers serialize only these types,
// never the persistence models.

// RunResponse is the API shape of a run: the stored pipeline YAML and
// params redacted, the pipeline version read from the YAML.
type RunResponse struct {
	ID                string     `json:"id"`
	ProjectID         string     `json:"project_id"`
	ScheduleID        string     `json:"schedule_id,omitempty"`
	Experiment        string     `json:"experiment,omitempty"`
	PipelineName      string     `json:"pipeline_name"`
	PipelineVersion   int        `json:"pipeline_version,omitempty"`
	Status            string     `json:"status"`
	StartedAt         time.Time  `json:"started_at"`
	EndedAt           *time.Time `json:"ended_at,omitempty"`
	ScheduledAt       *time.Time `json:"scheduled_at,omitempty"`
	PipelineYAML      string     `json:"pipeline_yaml,omitempty"`
	ParamsJSON        string     `json:"params_json,omitempty"`
	CreatedBy         string     `json:"created_by,omitempty"`
	TemplateVersionID string     `json:"template_version_id,omitempty"`
}

// NewRunResponse builds the API shape of r.
func NewRunResponse(r *Run) RunResponse {
	return RunResponse{
		ID:                r.ID,
		ProjectID:         r.ProjectID,
		ScheduleID:        r.ScheduleID,
		Experiment:        r.Experiment,
		PipelineName:      r.PipelineName,
		PipelineVersion:   r.VersionFromYAML(),
		Status:            r.Status,
		StartedAt:         r.StartedAt,
		EndedAt:           r.EndedAt,
		ScheduledAt:       r.ScheduledAt,
		PipelineYAML:      redact.String(r.PipelineYAML),
		ParamsJSON:        redact.String(r.ParamsJSON),
		CreatedBy:         r.CreatedBy,
		TemplateVersionID: r.TemplateVersionID,
	}
}

// NewRunResponses builds the API shape of each run; never nil.
func NewRunResponses(runs []*Run) []RunResponse {
	out := make([]RunResponse, 0, len(runs))
	for _, r := range runs {
		out = append(out, NewRunResponse(r))
	}
	return out
}

// StepResponse is the API shape of a run step.
type StepResponse struct {
	ProjectID string     `json:"project_id"`
	RunID     string     `json:"run_id"`
	StepName  string     `json:"step_name"`
	Status    string     `json:"status"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	Error     string     `json:"error,omitempty"`
	Attempts  int        `json:"attempts"`
}

// NewStepResponses builds the API shape of each step; never nil.
func NewStepResponses(steps []*Step) []StepResponse {
	out := make([]StepResponse, 0, len(steps))
	for _, s := range steps {
		out = append(out, StepResponse{
			ProjectID: s.ProjectID,
			RunID:     s.RunID,
			StepName:  s.StepName,
			Status:    s.Status,
			StartedAt: s.StartedAt,
			EndedAt:   s.EndedAt,
			Error:     s.Error,
			Attempts:  s.Attempts,
		})
	}
	return out
}

// RunWithStepsResponse is a run with its steps, the list shape for
// include_steps=true: the run's fields are promoted into the outer object.
type RunWithStepsResponse struct {
	RunResponse
	Steps []StepResponse `json:"steps"`
}

// RunDetailResponse is the body of GET /runs/{id}.
type RunDetailResponse struct {
	Run   RunResponse    `json:"run"`
	Steps []StepResponse `json:"steps"`
}

// RunCreatedResponse names the run a POST started (create, rerun, retry).
type RunCreatedResponse struct {
	RunID string `json:"run_id"`
}

// RunStatusResponse is the body of POST /runs/{id}/cancel: the run's
// status after the request.
type RunStatusResponse struct {
	Status string `json:"status"`
}

// RerunRequest is the optional body of POST /runs/{id}/rerun.
type RerunRequest struct {
	FailedOnly bool `json:"failed_only"`
}

// ExperimentSummaryResponse is the API shape of one experiment aggregate.
type ExperimentSummaryResponse struct {
	Name    string `json:"name"`
	Runs    int    `json:"runs"`
	Success int    `json:"success"`
	Failed  int    `json:"failed"`
	Running int    `json:"running"`
	Latest  string `json:"latest"`
}

// NewExperimentSummaryResponses builds the API shape of each summary;
// never nil.
func NewExperimentSummaryResponses(rows []ExperimentSummary) []ExperimentSummaryResponse {
	out := make([]ExperimentSummaryResponse, 0, len(rows))
	for _, s := range rows {
		out = append(out, ExperimentSummaryResponse(s))
	}
	return out
}

// LogLineResponse is the API shape of one step log line, in the JSON list
// and in each frame of the log stream.
type LogLineResponse struct {
	ID        int64     `json:"id"`
	EventID   string    `json:"event_id,omitempty"`
	ProjectID string    `json:"project_id"`
	RunID     string    `json:"run_id"`
	StepName  string    `json:"step_name"`
	Ts        time.Time `json:"ts"`
	Stream    string    `json:"stream"`
	Line      string    `json:"line"`
}

// NewLogLineResponse builds the API shape of l.
func NewLogLineResponse(l statsstore.LogLine) LogLineResponse {
	return LogLineResponse(l)
}

// NewLogLineResponses builds the API shape of each line; never nil.
func NewLogLineResponses(lines []statsstore.LogLine) []LogLineResponse {
	out := make([]LogLineResponse, 0, len(lines))
	for _, l := range lines {
		out = append(out, NewLogLineResponse(l))
	}
	return out
}

// MetricPointResponse is the API shape of one recorded metric value.
type MetricPointResponse struct {
	ID        int64     `json:"id"`
	EventID   string    `json:"event_id,omitempty"`
	ProjectID string    `json:"project_id"`
	RunID     string    `json:"run_id"`
	StepName  string    `json:"step_name"`
	Key       string    `json:"key"`
	Value     float64   `json:"value"`
	Ts        time.Time `json:"ts"`
}

// NewMetricPointResponses builds the API shape of each point; never nil.
func NewMetricPointResponses(points []statsstore.MetricPoint) []MetricPointResponse {
	out := make([]MetricPointResponse, 0, len(points))
	for _, p := range points {
		out = append(out, MetricPointResponse(p))
	}
	return out
}

// StatsCapabilitiesResponse is the body of GET /stats/capabilities: what
// the Member's statistics backends support and their current health.
type StatsCapabilitiesResponse struct {
	FullTextSearch  bool   `json:"full_text_search"`
	TimeRange       bool   `json:"time_range"`
	MetricKeyFilter bool   `json:"metric_key_filter"`
	Healthy         bool   `json:"healthy"`
	Degraded        bool   `json:"degraded"`
	PendingBytes    int64  `json:"pending_bytes"`
	LastError       string `json:"last_error,omitempty"`
	LogsBackend     string `json:"logs_backend"`
	MetricsBackend  string `json:"metrics_backend"`
}

// NewStatsCapabilitiesResponse builds the API shape of a store's
// capabilities and health.
func NewStatsCapabilitiesResponse(c statsstore.Capabilities, h statsstore.Health) StatsCapabilitiesResponse {
	return StatsCapabilitiesResponse{
		FullTextSearch:  c.FullTextSearch,
		TimeRange:       c.TimeRange,
		MetricKeyFilter: c.MetricKeyFilter,
		Healthy:         h.Healthy,
		Degraded:        h.Degraded,
		PendingBytes:    h.PendingBytes,
		LastError:       h.LastError,
		LogsBackend:     c.LogsBackend,
		MetricsBackend:  c.MetricsBackend,
	}
}
