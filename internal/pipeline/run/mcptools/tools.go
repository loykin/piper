// Package mcptools gives an MCP client the templates, experiments and runs of
// a project in the shapes of the REST API, reads the logs and artifacts of its
// runs in parts that an agent can take in, lets it save a template version
// (internal/template), ask for runs of one (internal/runrequest) and arrange
// the charts of an experiment (internal/experimentchart). Pipeline YAML only
// ever becomes a new version: nothing here runs it.
package mcptools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/loykin/piper/internal/experimentchart"
	"github.com/loykin/piper/internal/listing"
	piperMCP "github.com/loykin/piper/internal/mcp"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/runrequest"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/statsstore"
	"github.com/loykin/piper/internal/template"
)

// Deps are the Member's own repositories and statistics, and the hooks that
// guard the same reads over REST.
type Deps struct {
	Runs      run.Repository
	Steps     run.StepRepository
	Templates template.Repository
	Metrics   statsstore.MetricBackend
	Hooks     run.RunHooks
	Requests  *runrequest.Service
	Cancel    func(ctx context.Context, projectID, runID string) error
	Charts    *experimentchart.Service
	StepLog   run.StepLogFunc
	Artifacts run.ArtifactProvider
	// ArtifactContents says whether the project's admins let agents read what
	// is in artifacts.
	ArtifactContents func(ctx context.Context, projectID string) (bool, error)
	SaveTemplate     func(ctx context.Context, projectID string, s template.Submission) (*template.Template, error)
}

// pipelineGuide is what a pipeline's author has to know and its YAML does not show.
const pipelineGuide = "In a step, run.command is a list that no shell reads, so write [sh, -c, \"...\"] for one. " +
	"A parameter lr is the environment variable PIPER_PARAM_lr. " +
	"What the step keeps goes under $PIPER_OUTPUT_DIR and is named in outputs ({name, path}, the path under that directory); " +
	"a later step names it in inputs ({name, from: step/artifact}) and depends_on, and finds it under $PIPER_INPUT_DIR/<name>. " +
	"A step records a metric by printing a line PIPER_METRIC accuracy=0.94, more than once for a curve, " +
	"or its last values by writing {\"accuracy\": 0.94}, numbers only, to $PIPER_OUTPUT_DIR/.metrics.json; " +
	"spec.metrics may say what they mean ({name, label, description, unit, goal: highest or lowest})."

const (
	defaultLimit = 25
	maxLimit     = 100
)

// request is one HTTP request's tools: the hooks take the request, and the
// project is the one it is authorized for.
type request struct {
	Deps
	http      *http.Request
	projectID string
	actor     runrequest.Actor
}

// Tools returns the tools for one request of an MCP client.
func (d Deps) Tools(r *http.Request, clientID string) map[string]piperMCP.Tool {
	pctx, _ := project.FromContext(r.Context())
	q := request{Deps: d, http: r, projectID: pctx.ID, actor: runrequest.ActorFrom(r.Context(), clientID)}
	page := fmt.Sprintf(`"limit":{"type":"integer","minimum":1,"maximum":%d,"default":%d},"offset":{"type":"integer","minimum":0}`, maxLimit, defaultLimit)
	tools := map[string]piperMCP.Tool{}
	add := func(name, title, description, properties, required string, handler piperMCP.ToolHandlerFunc) {
		no := false
		tools[name] = piperMCP.Tool{
			Definition: piperMCP.ToolDefinition{
				Name: name, Title: title, Description: description,
				InputSchema: json.RawMessage(`{"type":"object","properties":{` + properties + `},"required":[` + required + `],"additionalProperties":false}`),
				Annotations: piperMCP.ToolAnnotations{Title: title, ReadOnlyHint: true, DestructiveHint: &no, IdempotentHint: true},
			},
			Handler: handler,
		}
	}
	add("piper_list_pipeline_templates", "List pipeline templates",
		"List the pipeline template versions of this project, without their YAML. Each version has its own id.",
		`"name":{"type":"string","description":"Only the versions of this template"},"search":{"type":"string","description":"Only those whose name or description contains this"},`+page, "", q.listTemplates)
	add("piper_get_pipeline_template", "Get pipeline template",
		"Get one template version with its YAML: its steps with their default params, and in spec.parameters what a run may give them.",
		`"id":{"type":"string","description":"Template version id"}`, `"id"`, q.getTemplate)
	add("piper_list_experiments", "List experiments",
		"List the experiments (runs compared under one name) with how many runs succeeded, failed or are running.",
		`"search":{"type":"string","description":"Only experiments whose name contains this"},`+page, "", q.listExperiments)
	add("piper_list_runs", "List runs",
		"List runs, newest first, each with the parameters it was given and the last value of every metric as \"step/metric\". Give an experiment to compare its runs. Parameters absent here kept the template's defaults; piper_get_run shows those. metric_definitions says what the metrics mean where the pipeline declares it: a name is \"metric\" in every step or \"step/metric\", with its label, unit and which end is best (goal).",
		`"experiment":{"type":"string"},"pipeline_name":{"type":"string"},"status":{"type":"string","enum":["running","success","failed","canceled"]},"search":{"type":"string","description":"Only runs whose name, pipeline or id contains this"},`+page, "", q.listRuns)
	add("piper_get_run", "Get run",
		"Get one run: its pipeline as it ran, the status, attempts and error of every step, the last value of every metric, what the pipeline declares of them in metric_definitions, and for a run of an experiment the default and effective inputs of each step. deletion is there when retention deletes or deleted its files.",
		`"id":{"type":"string","description":"Run id"}`, `"id"`, q.getRun)
	add("piper_read_step_log", "Read step log",
		"Read the log of a run's step, also while it runs: by default its last lines. start_line reads from a line on, next_line in the answer is where to go on. search answers only the lines that match, with their numbers.",
		fmt.Sprintf(`"run_id":{"type":"string"},"step":{"type":"string","description":"Step name, from piper_get_run"},"attempt":{"type":"integer","minimum":1,"description":"An earlier attempt; the last one if absent"},"start_line":{"type":"integer","minimum":1,"description":"First line to read, or to search from"},"max_lines":{"type":"integer","minimum":1,"maximum":%d,"default":%d},"search":{"type":"string","description":"Regular expression (RE2), case-insensitive, such as error|warning"},"context":{"type":"integer","minimum":0,"maximum":%d,"description":"Lines to add before and after each match"}`, maxLogLines, defaultLogLines, maxLogContext),
		`"run_id","step"`, q.readStepLog)
	add("piper_list_run_artifacts", "List run artifacts",
		"List the files a run's steps kept, with their size, as the paths piper_read_run_artifact takes.",
		fmt.Sprintf(`"run_id":{"type":"string"},"step":{"type":"string","description":"Only the files of this step"},"limit":{"type":"integer","minimum":1,"maximum":%d,"default":%d},"offset":{"type":"integer","minimum":0}`, maxArtifacts, maxLimit),
		`"run_id"`, q.listArtifacts)
	add("piper_read_run_artifact", "Read run artifact",
		"Read a text file a run kept, such as JSON, CSV or a log. A notebook (.ipynb) is answered as its cells with their text output and errors, without images. A long file comes in parts: next_offset is where to go on. Of a binary file only the size is given.",
		fmt.Sprintf(`"run_id":{"type":"string"},"path":{"type":"string","description":"step/artifact/file, from piper_list_run_artifacts"},"offset":{"type":"integer","minimum":0,"description":"Byte to read from"},"max_bytes":{"type":"integer","minimum":%d,"maximum":%d,"default":%d}`, utf8.UTFMax, maxAnswerBytes, maxAnswerBytes),
		`"run_id","path"`, q.readArtifact)
	add("piper_read_run_table", "Read run table",
		"Read rows of a CSV or TSV file a run kept: only the columns you name, and only the rows whose cells are one of the values you give. Answers what each column is (number, time or text), how many rows match and the first of them; next_offset is where to go on. It does not count or group.",
		fmt.Sprintf(`"run_id":{"type":"string"},"path":{"type":"string","description":"step/artifact/file, from piper_list_run_artifacts"},"columns":{"type":"array","items":{"type":"string"},"description":"All if absent"},"where":{"type":"array","description":"Every entry has to match","items":{"type":"object","properties":{"column":{"type":"string"},"values":{"type":"array","minItems":1,"items":{"type":["string","number","null"]}}},"required":["column","values"],"additionalProperties":false}},"limit":{"type":"integer","minimum":1,"maximum":%d,"default":%d},"offset":{"type":"integer","minimum":0}`, maxTableRows, defaultTableRows),
		`"run_id","path"`, q.readTable)
	add("piper_get_experiment_charts", "Get experiment charts",
		"Get what people put on an experiment's page: its description and the charts they arranged, with the revision to save them again by. arranged is false when the page shows its default charts. It does not check the name: an experiment that has no run answers this too.",
		`"experiment":{"type":"string"}`, `"experiment"`, q.getCharts)
	add("piper_get_run_request", "Get run request",
		"Get what became of piper_start_runs: whether an admin still has to approve it, and once started its run ids. Follow the runs themselves with piper_list_runs or piper_get_run.",
		`"id":{"type":"string","description":"Run request id"}`, `"id"`, q.getRequest)

	// The MCP endpoint admits viewers for the tools above.
	write := func(name, title, description, properties, required string, destructive bool, handler piperMCP.ToolHandlerFunc) {
		add(name, title, description, properties, required, func(ctx context.Context, raw json.RawMessage) (*piperMCP.ToolCallResult, error) {
			if q.actor.Role < security.ProjectRoleMember {
				return nil, errors.New(name + " requires the member role or above")
			}
			return handler(ctx, raw)
		})
		tool := tools[name]
		tool.Definition.Annotations = piperMCP.ToolAnnotations{Title: title, DestructiveHint: &destructive}
		tools[name] = tool
	}
	write("piper_save_pipeline_template", "Save pipeline template",
		"Save a pipeline as a new template, or as the next version of the template with the same metadata.name. It runs nothing and changes no version that exists; people see that an agent saved it. The YAML is checked first, and what is wrong with it is the answer. Start from the YAML of a version that works (piper_get_pipeline_template), and leave metadata.version out to get the next one. "+pipelineGuide,
		`"yaml":{"type":"string","description":"The whole pipeline: apiVersion: piper/v1, kind: Pipeline"},"volume_id":{"type":"string","description":"Needed when a step runs a file of a notebook volume (run.source local with run.path), which is copied now; from piper_list_notebook_servers"}`,
		`"yaml"`, false, q.saveTemplate)
	write("piper_start_runs", "Start runs",
		"Start runs of a saved template version: one, or a sweep of several under one experiment name. Returns a run request with the run ids, or one that waits for a project admin's approval; read it again with piper_get_run_request. A wrong parameter is refused and starts nothing; where the template declares no spec.parameters, names it does not have are only listed in unchecked_params.",
		fmt.Sprintf(`"template_version_id":{"type":"string","description":"From piper_list_pipeline_templates"},"experiment":{"type":"string","description":"Name to compare the runs under; needed for several runs"},"runs":{"type":"array","minItems":1,"maxItems":%d,"description":"One entry per run","items":{"type":"object","properties":{"name":{"type":"string"},"params":{"type":"object","description":"Overrides; what is left out keeps the template's value"}},"additionalProperties":false}},"idempotency_key":{"type":"string","maxLength":128,"description":"Repeat a call with the same key to get the same request instead of new runs"}`, template.MaxSweepRuns),
		`"template_version_id","runs"`, true, q.startRuns)
	write("piper_save_experiment_charts", "Save experiment charts",
		"Replace the charts on an experiment's page, its description or both, for everybody in the project; what you leave out stays. Give all of the charts: read the present ones with piper_get_experiment_charts, keep those people made, and pass their revision. While nobody saved any, the page shows default charts of every metric and parameter; saved ones take their place. Charts can be saved before the first run. Names of metrics, files and columns are not checked: a run without one says so in the chart and the others are drawn, so read them from a run where there is one.",
		`"experiment":{"type":"string"},"revision":{"type":"string","description":"From piper_get_experiment_charts; leave out when it had none"},"description":{"type":"string","maxLength":5000,"description":"Plain text: what the experiment asks and what came out"},"charts":{"type":"array","items":`+chartSchema+`}`,
		`"experiment"`, true, q.saveCharts)
	write("piper_cancel_run_request", "Cancel run request",
		"Take back a run request that still waits for approval: your own, or any as an admin.",
		`"id":{"type":"string","description":"Run request id"}`, `"id"`, true, q.cancelRequest)
	write("piper_cancel_run", "Cancel run", "Cancel a run that has not ended.",
		`"id":{"type":"string","description":"Run id"}`, `"id"`, true, q.cancelRun)
	return tools
}

type args struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Experiment   string `json:"experiment"`
	PipelineName string `json:"pipeline_name"`
	Status       string `json:"status"`
	Search       string `json:"search"`
	Limit        *int   `json:"limit"`
	Offset       int    `json:"offset"`
}

func invalid(format string, a ...any) error {
	return &piperMCP.ProtocolError{Code: piperMCP.CodeInvalidParams, Message: fmt.Sprintf(format, a...)}
}

// decode reads a tool's arguments into into, which has the defaults.
func decode(raw json.RawMessage, into any) error {
	if len(raw) == 0 {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return invalid("arguments: %v", err)
	}
	return nil
}

func readArgs(raw json.RawMessage) (args, int, error) {
	var a args
	if err := decode(raw, &a); err != nil {
		return a, 0, err
	}
	limit := defaultLimit
	if a.Limit != nil {
		limit = *a.Limit
	}
	if limit < 1 || limit > maxLimit {
		return a, 0, invalid("limit must be between 1 and %d", maxLimit)
	}
	if a.Offset < 0 {
		return a, 0, invalid("offset must not be negative")
	}
	return a, limit, nil
}

func (a args) query(limit int) listing.Query {
	return listing.Query{Limit: limit, Offset: a.Offset, Search: strings.TrimSpace(a.Search)}
}

func readID(raw json.RawMessage) (string, error) {
	a, _, err := readArgs(raw)
	if err == nil && strings.TrimSpace(a.ID) == "" {
		err = invalid("id is required")
	}
	return a.ID, err
}

// internal keeps the cause of a server fault in the log, as the REST API does.
func internal(what string, err error) error {
	slog.Error("mcp read failed", "what", what, "err", err)
	return errors.New(what + " could not be read; the server log says why")
}

type templateItem struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Version     int       `json:"version"`
	Description string    `json:"description"`
	Tags        []string  `json:"tags"`
	ClientID    string    `json:"client_id,omitempty"` // of the agent that saved it
	CreatedAt   time.Time `json:"created_at"`
}

func (q request) listTemplates(ctx context.Context, raw json.RawMessage) (*piperMCP.ToolCallResult, error) {
	a, limit, err := readArgs(raw)
	if err != nil {
		return nil, err
	}
	templates, err := q.Templates.List(ctx, q.projectID, template.Filter{Name: a.Name, Query: a.query(limit)})
	if err != nil {
		return nil, internal("templates", err)
	}
	items := make([]templateItem, 0, len(templates.Items))
	for _, t := range template.NewTemplateResponses(templates.Items) {
		items = append(items, templateItem{ID: t.ID, Name: t.Name, Version: t.Version, Description: t.Description, Tags: t.Tags, ClientID: t.ClientID, CreatedAt: t.CreatedAt})
	}
	return listed("template version(s)", "templates", items, len(items), templates.Total)
}

func (q request) getTemplate(ctx context.Context, raw json.RawMessage) (*piperMCP.ToolCallResult, error) {
	id, err := readID(raw)
	if err != nil {
		return nil, err
	}
	t, err := q.Templates.Get(ctx, q.projectID, id)
	if err != nil {
		return nil, internal("the template", err)
	}
	if t == nil {
		return nil, fmt.Errorf("template version %q not found", id)
	}
	return piperMCP.TextResult(fmt.Sprintf("template %s v%d", t.Name, t.Version), template.NewTemplateResponse(t))
}

// allowed is what the server's hook lets this request list.
func (q request) allowed(ctx context.Context) (run.RunFilter, error) {
	if q.Hooks == nil {
		return run.RunFilter{}, nil
	}
	return q.Hooks.BeforeListRuns(ctx, q.http)
}

func (q request) listExperiments(ctx context.Context, raw json.RawMessage) (*piperMCP.ToolCallResult, error) {
	a, limit, err := readArgs(raw)
	if err != nil {
		return nil, err
	}
	filter, err := q.allowed(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Runs.ListExperiments(ctx, q.projectID, run.ExperimentFilter{PipelineName: filter.PipelineName, Query: a.query(limit)})
	if err != nil {
		return nil, internal("experiments", err)
	}
	return listed("experiment(s)", "experiments", run.NewExperimentSummaryResponses(rows.Items), len(rows.Items), rows.Total)
}

type runItem struct {
	ID              string             `json:"id"`
	Name            string             `json:"name,omitempty"`
	Experiment      string             `json:"experiment,omitempty"`
	PipelineName    string             `json:"pipeline_name"`
	PipelineVersion int                `json:"pipeline_version,omitempty"`
	Status          string             `json:"status"`
	StartedAt       time.Time          `json:"started_at"`
	EndedAt         *time.Time         `json:"ended_at,omitempty"`
	Params          json.RawMessage    `json:"params"`
	Metrics         map[string]float64 `json:"metrics"`
}

// metrics is every metric's last value by "step/metric".
func (q request) metrics(ctx context.Context, runID string) (map[string]float64, error) {
	points, err := statsstore.LatestMetrics(ctx, q.Metrics, statsstore.MetricQuery{ProjectID: q.projectID, RunID: runID})
	if err != nil {
		return nil, internal("metrics", err)
	}
	values := make(map[string]float64, len(points))
	for _, p := range points {
		values[p.StepName+"/"+p.Key] = p.Value
	}
	return values, nil
}

func (q request) listRuns(ctx context.Context, raw json.RawMessage) (*piperMCP.ToolCallResult, error) {
	a, limit, err := readArgs(raw)
	if err != nil {
		return nil, err
	}
	filter, err := q.allowed(ctx)
	if err != nil {
		return nil, err
	}
	if a.PipelineName != "" {
		if filter.PipelineName != "" && filter.PipelineName != a.PipelineName {
			return piperMCP.TextResult("0 of 0 run(s)", map[string]any{"runs": []runItem{}, "total": 0, "metric_definitions": []pipeline.Metric{}})
		}
		filter.PipelineName = a.PipelineName
	}
	filter.Experiment, filter.Status, filter.Query = a.Experiment, a.Status, a.query(limit)
	page, err := q.Runs.List(ctx, q.projectID, filter)
	if err != nil {
		return nil, internal("runs", err)
	}
	runs := page.Items
	items := make([]runItem, 0, len(runs))
	for _, r := range runs {
		metrics, err := q.metrics(ctx, r.ID)
		if err != nil {
			return nil, err
		}
		params := json.RawMessage(r.ParamsJSON)
		if !json.Valid(params) {
			params = json.RawMessage("{}")
		}
		items = append(items, runItem{
			ID: r.ID, Name: r.Name, Experiment: r.Experiment, PipelineName: r.PipelineName, PipelineVersion: r.PipelineVersion,
			Status: r.Status, StartedAt: r.StartedAt, EndedAt: r.EndedAt, Params: params, Metrics: metrics,
		})
	}
	return piperMCP.TextResult(fmt.Sprintf("%d of %d run(s)", len(items), page.Total), map[string]any{
		"runs": items, "total": page.Total, "metric_definitions": run.MetricDefinitions(runs),
	})
}

// run is the project's run, if the server's hook lets this request see it.
func (q request) run(ctx context.Context, id string) (*run.Run, error) {
	r, err := q.Runs.Get(ctx, q.projectID, id)
	if err != nil {
		return nil, internal("the run", err)
	}
	if r == nil {
		return nil, fmt.Errorf("run %q not found", id)
	}
	if q.Hooks != nil {
		if err := q.Hooks.BeforeGetRun(ctx, q.http, id); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// runWithFiles is a run whose files can be read: an agent must not take deleted
// ones for files the run never wrote.
func (q request) runWithFiles(ctx context.Context, id string) (*run.Run, error) {
	r, err := q.run(ctx, id)
	if err != nil || r.Deletion == "" {
		return r, err
	}
	if r.FilesDeletedAt != nil {
		return nil, fmt.Errorf("retention deleted the files and logs of run %q on %s; its parameters and metrics are kept", id, r.FilesDeletedAt.Format(time.DateOnly))
	}
	return nil, fmt.Errorf("retention is deleting the files and logs of run %q", id)
}

func (q request) getRun(ctx context.Context, raw json.RawMessage) (*piperMCP.ToolCallResult, error) {
	id, err := readID(raw)
	if err != nil {
		return nil, err
	}
	r, err := q.run(ctx, id)
	if err != nil {
		return nil, err
	}
	steps, err := q.Steps.List(ctx, q.projectID, id)
	if err != nil {
		return nil, internal("the steps", err)
	}
	metrics, err := q.metrics(ctx, id)
	if err != nil {
		return nil, err
	}
	return piperMCP.TextResult(fmt.Sprintf("run %s: %s", id, r.Status), struct {
		run.RunDetailResponse
		Metrics map[string]float64 `json:"metrics"`
	}{run.RunDetailResponse{Run: run.NewRunResponse(r), Steps: run.NewStepResponses(steps)}, metrics})
}

func listed(what, key string, items any, count, total int) (*piperMCP.ToolCallResult, error) {
	return piperMCP.TextResult(fmt.Sprintf("%d of %d %s", count, total, what), map[string]any{key: items, "total": total})
}
