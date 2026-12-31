package run

import (
	"encoding/json"
	"time"

	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/proto"

	"github.com/loykin/piper/internal/statsstore"
)

// The types in this file are the run domain's HTTP request and response
// bodies. Each response is built by its constructor, the one place its wire
// shape is decided; handlers serialize only these types,
// never the persistence models.

// StepInput describes configured inputs, including those of skipped steps.
type StepInput struct {
	Defaults  map[string]any `json:"defaults"`
	Effective map[string]any `json:"effective"`
}

// stepInputs is what the runs of an experiment are compared by.
func stepInputs(r *Run, pl *pipeline.Pipeline) map[string]StepInput {
	if r.Experiment == "" || pl == nil {
		return nil
	}
	var overrides map[string]any
	if r.ParamsJSON != "" && json.Unmarshal([]byte(r.ParamsJSON), &overrides) != nil {
		return nil
	}
	inputs := make(map[string]StepInput, len(pl.Spec.Steps))
	for _, step := range pl.Spec.Steps {
		defaults := step.Params
		if defaults == nil {
			defaults = map[string]any{}
		}
		if _, err := json.Marshal(defaults); err != nil {
			return nil
		}
		inputs[step.Name] = StepInput{Defaults: defaults, Effective: proto.MergeParams(defaults, overrides)}
	}
	return inputs
}

func metricDefinitions(pl *pipeline.Pipeline) []pipeline.Metric {
	if pl == nil {
		return nil
	}
	return pl.Spec.Metrics
}

// MetricDefinitions says what the metrics of runs, the newest first, mean: of a
// name that several declare, what the newest says.
func MetricDefinitions(runs []*Run) []pipeline.Metric {
	merged := []pipeline.Metric{}
	seen := map[string]bool{}
	for _, r := range runs {
		pl, err := pipeline.Parse([]byte(r.PipelineYAML))
		if err != nil {
			continue
		}
		for _, m := range pl.Spec.Metrics {
			if !seen[m.Name] {
				seen[m.Name] = true
				merged = append(merged, m)
			}
		}
	}
	return merged
}

// RunResponse is the API shape of a run: the pipeline YAML and params as
// stored.
type RunResponse struct {
	StepInputs        map[string]StepInput `json:"step_inputs,omitempty"`
	MetricDefinitions []pipeline.Metric    `json:"metric_definitions,omitempty"`
	ID                string               `json:"id"`
	ProjectID         string               `json:"project_id"`
	Name              string               `json:"name,omitempty"`
	ScheduleID        string               `json:"schedule_id,omitempty"`
	ScheduleName      string               `json:"schedule_name,omitempty"`
	Experiment        string               `json:"experiment,omitempty"`
	PipelineName      string               `json:"pipeline_name"`
	PipelineVersion   int                  `json:"pipeline_version,omitempty"`
	Status            string               `json:"status"`
	StartedAt         time.Time            `json:"started_at"`
	EndedAt           *time.Time           `json:"ended_at,omitempty"`
	ScheduledAt       *time.Time           `json:"scheduled_at,omitempty"`
	PipelineYAML      string               `json:"pipeline_yaml,omitempty"`
	ParamsJSON        string               `json:"params_json,omitempty"`
	CreatedBy         string               `json:"created_by,omitempty"`
	TemplateVersionID string               `json:"template_version_id,omitempty"`
	Keep              bool                 `json:"keep"`
	Deletion          string               `json:"deletion,omitempty"`
	FilesDeletedAt    *time.Time           `json:"files_deleted_at,omitempty"`
}

// NewRunResponse builds the API shape of r.
func NewRunResponse(r *Run) RunResponse {
	// Derived data comes solely from the run's snapshot. An unreadable one
	// must not prevent reading the rest of the run.
	pl, err := pipeline.Parse([]byte(r.PipelineYAML))
	if err != nil {
		pl = nil
	}
	return RunResponse{
		StepInputs:        stepInputs(r, pl),
		MetricDefinitions: metricDefinitions(pl),
		ID:                r.ID,
		ProjectID:         r.ProjectID,
		Name:              r.Name,
		ScheduleID:        r.ScheduleID,
		ScheduleName:      r.ScheduleName,
		Experiment:        r.Experiment,
		PipelineName:      r.PipelineName,
		PipelineVersion:   r.PipelineVersion,
		Status:            r.Status,
		StartedAt:         r.StartedAt,
		EndedAt:           r.EndedAt,
		ScheduledAt:       r.ScheduledAt,
		PipelineYAML:      r.PipelineYAML,
		ParamsJSON:        r.ParamsJSON,
		CreatedBy:         r.CreatedBy,
		Keep:              r.Keep,
		Deletion:          r.Deletion,
		FilesDeletedAt:    r.FilesDeletedAt,
		TemplateVersionID: r.TemplateVersionID,
	}
}

// NewRunResponses builds the API shape of each run of a list, without its
// YAML, which GET /runs/{id} answers; never nil.
func NewRunResponses(runs []*Run) []RunResponse {
	out := make([]RunResponse, 0, len(runs))
	for _, r := range runs {
		row := NewRunResponse(r)
		row.PipelineYAML = ""
		out = append(out, row)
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

// RunDetailResponse is the body of GET /runs/{id}.
type RunDetailResponse struct {
	Run       RunResponse    `json:"run"`
	Steps     []StepResponse `json:"steps"`
	Retention Retention      `json:"retention"`
}

// RunCreatedResponse names the run a POST started (create, rerun).
type RunCreatedResponse struct {
	RunID string `json:"run_id"`
}

// RunStatusResponse is the body of POST /runs/{id}/cancel and
// /runs/{id}/retry: the run's status after the request.
type RunStatusResponse struct {
	Status string `json:"status"`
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

// PipelineSummaryResponse is the API shape of a pipeline that has runs.
type PipelineSummaryResponse struct {
	Name   string `json:"name"`
	Latest string `json:"latest"`
}

// NewPipelineSummaryResponses builds the API shape of each; never nil.
func NewPipelineSummaryResponses(rows []PipelineSummary) []PipelineSummaryResponse {
	out := make([]PipelineSummaryResponse, 0, len(rows))
	for _, p := range rows {
		out = append(out, PipelineSummaryResponse(p))
	}
	return out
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
