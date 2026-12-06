package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"

	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/membertunnel"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/internal/runlifecycle"
	"github.com/loykin/piper/pkg/pipeline/run"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/security"
	"github.com/loykin/piper/pkg/statsstore"
)

// localMemberClient is this process's execution plane as a Member: the
// typed run RPCs (memberclient.Client) and the project relay
// (projectclient.Client, StreamClient) over its own repositories and its
// Member project router. It is a thin translation layer over the runs
// Manager (internal/runlifecycle) — pinning project context and unpacking
// wire DTOs, not duplicating run business logic.
//
// Only a membertunnel.Endpoint calls it, after verifying the call's signed
// delegation: through the in-process transport for the Home's Local Member
// (localTransport) and through the gRPC tunnel in member mode
// (RunMemberTunnel). The Home never calls it directly
// (docs/design/control-execution-split.md §1).
type localMemberClient struct {
	p              *App
	projectHandler http.Handler
}

func (p *App) newLocalMember() *localMemberClient {
	return &localMemberClient{p: p, projectHandler: p.newMemberProjectRouter()}
}

// localTransport returns the in-process transport to this process's Local
// Member, for a Home whose id is homeID. Each transport signs with its own
// random key.
func (p *App) localTransport(homeID string) *membertunnel.InProcess {
	member := p.newLocalMember()
	return membertunnel.NewInProcess(homeID, member, member)
}

// RunMemberTunnel serves this execution plane as Member cfg.MemberID over
// the outbound gRPC tunnel to its Home until ctx ends, reconnecting on
// disconnect. Every call is verified by the Member endpoint against
// cfg.Token before it reaches the Member.
func (p *App) RunMemberTunnel(ctx context.Context, cfg membertunnel.Config) error {
	member := p.newLocalMember()
	return membertunnel.NewClient(cfg, member, member).Run(ctx)
}

// withProjectContext pins ctx's project.Context to exactly what the
// verified delegation carries (ref/auth), rather than trusting whatever
// project.Context the incoming ctx already happens to carry
// (docs/design/federation.md#trust-model).
func withProjectContext(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef) context.Context {
	return project.WithContext(ctx, project.Context{ID: ref.ProjectID, Role: auth.Role})
}

func toRunSummary(r *run.Run) memberclient.RunSummary {
	version := r.VersionFromYAML()
	redacted := r.Redact()
	return memberclient.RunSummary{
		ID:                redacted.ID,
		ProjectID:         redacted.ProjectID,
		ScheduleID:        redacted.ScheduleID,
		Experiment:        redacted.Experiment,
		PipelineName:      redacted.PipelineName,
		PipelineVersion:   version,
		Status:            redacted.Status,
		StartedAt:         redacted.StartedAt,
		EndedAt:           redacted.EndedAt,
		ScheduledAt:       redacted.ScheduledAt,
		PipelineYAML:      redacted.PipelineYAML,
		ParamsJSON:        redacted.ParamsJSON,
		CreatedBy:         redacted.CreatedBy,
		TemplateVersionID: redacted.TemplateVersionID,
	}
}

func toStepSummary(s *run.Step) memberclient.StepSummary {
	return memberclient.StepSummary{
		ProjectID: s.ProjectID,
		RunID:     s.RunID,
		StepName:  s.StepName,
		Status:    s.Status,
		StartedAt: s.StartedAt,
		EndedAt:   s.EndedAt,
		Error:     s.Error,
		Attempts:  s.Attempts,
	}
}

func toStepSummaries(steps []*run.Step) []memberclient.StepSummary {
	out := make([]memberclient.StepSummary, 0, len(steps))
	for _, s := range steps {
		out = append(out, toStepSummary(s))
	}
	return out
}

// SubmitRun unpacks the wire DTO, pins the project context, and delegates to
// the Manager's idempotency-aware SubmitRun — see internal/runlifecycle's
// doc comment for the SHA-256/Claim/replay flow this used to implement here.
func (l *localMemberClient) SubmitRun(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, req memberclient.SubmitRunRequest) (memberclient.SubmitRunResponse, error) {
	if err := req.Validate(); err != nil {
		return memberclient.SubmitRunResponse{}, err
	}
	ctx = withProjectContext(ctx, auth, ref)
	runID, err := l.p.runs.SubmitRun(ctx, ref.ProjectID, req.IdempotencyKey, runlifecycle.RunRequest{
		YAML: req.YAML, TemplateVersionID: req.TemplateVersionID, Params: req.Params, Vars: req.Vars, Experiment: req.Experiment,
	})
	if err != nil {
		return memberclient.SubmitRunResponse{}, err
	}
	return memberclient.SubmitRunResponse{RunID: runID}, nil
}

func (l *localMemberClient) SubmitSweep(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, req memberclient.SubmitSweepRequest) (memberclient.SubmitSweepResponse, error) {
	if err := req.Validate(); err != nil {
		return memberclient.SubmitSweepResponse{}, err
	}
	ctx = withProjectContext(ctx, auth, ref)
	trials := make([]map[string]any, 0, len(req.Runs))
	for _, t := range req.Runs {
		trials = append(trials, t.Params)
	}
	resp, err := l.p.runs.StartSweep(ctx, ref.ProjectID, runlifecycle.SweepRequest{
		YAML: req.YAML, TemplateVersionID: req.TemplateVersionID, Experiment: req.Experiment, Trials: trials,
	})
	if err != nil {
		return memberclient.SubmitSweepResponse{}, err
	}
	return memberclient.SubmitSweepResponse{Experiment: resp.Experiment, RunIDs: resp.RunIDs}, nil
}

func (l *localMemberClient) ListRuns(ctx context.Context, _ memberclient.AuthContext, ref project.ProjectRef, req memberclient.ListRunsRequest) (memberclient.ListRunsResponse, error) {
	filter := run.RunFilter{
		Experiment:   req.Experiment,
		PipelineName: req.PipelineName,
		ScheduleID:   req.ScheduleID,
		Status:       req.Status,
		MetricStep:   req.MetricStep,
		MetricKey:    req.MetricKey,
		MetricOrder:  req.MetricOrder,
		Limit:        req.Limit,
		Offset:       req.Offset,
	}
	runs, err := l.p.repos.Run.List(ctx, ref.ProjectID, filter)
	if err != nil {
		return memberclient.ListRunsResponse{}, err
	}
	resp := memberclient.ListRunsResponse{Runs: make([]memberclient.RunSummary, 0, len(runs))}
	for _, r := range runs {
		resp.Runs = append(resp.Runs, toRunSummary(r))
	}
	if req.Limit > 0 {
		total, err := l.p.repos.Run.Count(ctx, ref.ProjectID, filter)
		if err != nil {
			return memberclient.ListRunsResponse{}, err
		}
		resp.Total = total
	}
	if req.IncludeSteps {
		runIDs := make([]string, 0, len(runs))
		for _, r := range runs {
			runIDs = append(runIDs, r.ID)
		}
		stepsByRun, err := l.p.repos.Step.ListByRuns(ctx, ref.ProjectID, runIDs)
		if err != nil {
			return memberclient.ListRunsResponse{}, err
		}
		resp.Steps = make(map[string][]memberclient.StepSummary, len(stepsByRun))
		for runID, steps := range stepsByRun {
			resp.Steps[runID] = toStepSummaries(steps)
		}
	}
	return resp, nil
}

func (l *localMemberClient) ListExperiments(ctx context.Context, _ memberclient.AuthContext, ref project.ProjectRef, req memberclient.ListExperimentsRequest) (memberclient.ListExperimentsResponse, error) {
	rows, total, err := l.p.repos.Run.ListExperiments(ctx, ref.ProjectID, run.ExperimentFilter{Name: req.Name, PipelineName: req.PipelineName, Limit: req.Limit, Offset: req.Offset})
	if err != nil {
		return memberclient.ListExperimentsResponse{}, err
	}
	resp := memberclient.ListExperimentsResponse{Experiments: make([]memberclient.ExperimentSummary, 0, len(rows)), Total: total}
	for _, row := range rows {
		resp.Experiments = append(resp.Experiments, memberclient.ExperimentSummary{
			Name: row.Name, Runs: row.Runs, Success: row.Success, Failed: row.Failed, Running: row.Running, Latest: row.Latest,
		})
	}
	return resp, nil
}

func (l *localMemberClient) GetRun(ctx context.Context, _ memberclient.AuthContext, ref project.ProjectRef, runID string) (memberclient.RunDetail, error) {
	r, err := l.p.repos.Run.Get(ctx, ref.ProjectID, runID)
	if err != nil || r == nil {
		return memberclient.RunDetail{}, memberclient.ErrRunNotFound
	}
	steps, err := l.p.repos.Step.List(ctx, ref.ProjectID, runID)
	if err != nil {
		steps = nil // best-effort, matches the handler's prior slog.Warn-and-continue behavior
	}
	return memberclient.RunDetail{Run: toRunSummary(r), Steps: toStepSummaries(steps)}, nil
}

func (l *localMemberClient) CancelRun(ctx context.Context, _ memberclient.AuthContext, ref project.ProjectRef, runID string) error {
	return l.p.CancelRun(ctx, ref.ProjectID, runID)
}

func (l *localMemberClient) RerunRun(ctx context.Context, _ memberclient.AuthContext, ref project.ProjectRef, runID string, failedOnly bool) (string, error) {
	return l.p.RerunRun(ctx, ref.ProjectID, runID, failedOnly)
}

// requireRun makes a run's sub-resources (steps, logs, metrics, artifacts)
// answer 404 for a run that doesn't exist, like the run itself, instead of
// an empty list that reads as "this run has none".
func (l *localMemberClient) requireRun(ctx context.Context, ref project.ProjectRef, runID string) error {
	if r, err := l.p.repos.Run.Get(ctx, ref.ProjectID, runID); err != nil || r == nil {
		return memberclient.ErrRunNotFound
	}
	return nil
}

func (l *localMemberClient) ListSteps(ctx context.Context, _ memberclient.AuthContext, ref project.ProjectRef, runID string) ([]memberclient.StepSummary, error) {
	if err := l.requireRun(ctx, ref, runID); err != nil {
		return nil, err
	}
	steps, err := l.p.repos.Step.List(ctx, ref.ProjectID, runID)
	if err != nil {
		return nil, err
	}
	return toStepSummaries(steps), nil
}

func (l *localMemberClient) RetryStep(ctx context.Context, _ memberclient.AuthContext, ref project.ProjectRef, runID, stepName string) (string, error) {
	return l.p.RetryStep(ctx, ref.ProjectID, runID, stepName)
}

func (l *localMemberClient) QueryLogs(ctx context.Context, _ memberclient.AuthContext, ref project.ProjectRef, req memberclient.QueryLogsRequest) (memberclient.QueryLogsResponse, error) {
	if err := l.requireRun(ctx, ref, req.RunID); err != nil {
		return memberclient.QueryLogsResponse{}, err
	}
	page, err := l.p.stats.Logs.QueryLogs(ctx, statsstore.LogQuery{ProjectID: ref.ProjectID, RunID: req.RunID, StepName: req.StepName, Cursor: req.Cursor, Since: req.Since, Until: req.Until, Search: req.Search, Limit: req.Limit})
	if err != nil {
		if errors.Is(err, statsstore.ErrInvalidCursor) {
			return memberclient.QueryLogsResponse{}, err
		}
		return memberclient.QueryLogsResponse{}, fmt.Errorf("%w: %v", statsstore.ErrBackendUnavailable, err)
	}
	return memberclient.QueryLogsResponse{Lines: page.Lines, NextCursor: page.NextCursor}, nil
}

func (l *localMemberClient) StatsCapabilities(context.Context, memberclient.AuthContext, project.ProjectRef) (statsstore.Capabilities, error) {
	capabilities := l.p.stats.Capabilities
	health := l.p.stats.Health()
	capabilities.Healthy, capabilities.Degraded = health.Healthy, health.Degraded
	capabilities.PendingBytes, capabilities.LastError = health.PendingBytes, health.LastError
	return capabilities, nil
}

func (l *localMemberClient) CreateProject(ctx context.Context, _ memberclient.AuthContext, ref project.ProjectRef) error {
	return l.p.CreateProject(ctx, ref.ProjectID)
}

func (l *localMemberClient) DeleteProject(ctx context.Context, _ memberclient.AuthContext, ref project.ProjectRef) error {
	return l.p.DeleteProject(ctx, ref.ProjectID)
}

func (l *localMemberClient) QueryMetrics(ctx context.Context, _ memberclient.AuthContext, ref project.ProjectRef, req memberclient.QueryMetricsRequest) (memberclient.QueryMetricsResponse, error) {
	if req.RunID != "" {
		if err := l.requireRun(ctx, ref, req.RunID); err != nil {
			return memberclient.QueryMetricsResponse{}, err
		}
	}
	if l.p.stats.Metrics == nil {
		return memberclient.QueryMetricsResponse{}, nil
	}
	page, err := l.p.stats.Metrics.QueryMetrics(ctx, statsstore.MetricQuery{ProjectID: ref.ProjectID, RunID: req.RunID, StepName: req.StepName, Keys: req.Keys, Cursor: req.Cursor, Since: req.Since, Until: req.Until, Limit: req.Limit})
	if err != nil {
		if errors.Is(err, statsstore.ErrInvalidCursor) {
			return memberclient.QueryMetricsResponse{}, err
		}
		return memberclient.QueryMetricsResponse{}, fmt.Errorf("%w: %v", statsstore.ErrBackendUnavailable, err)
	}
	return memberclient.QueryMetricsResponse{Points: page.Points, NextCursor: page.NextCursor}, nil
}

func (l *localMemberClient) ListArtifacts(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, runID string) ([]any, error) {
	if err := l.requireRun(ctx, ref, runID); err != nil {
		return nil, err
	}
	return (&piperArtifacts{p: l.p}).List(ctx, ref.ProjectID, runID)
}

func (l *localMemberClient) ServeArtifact(ctx context.Context, _ memberclient.AuthContext, ref project.ProjectRef, w http.ResponseWriter, r *http.Request, runID, step, path string) {
	if err := l.requireRun(ctx, ref, runID); err != nil {
		http.Error(w, "run not found", http.StatusNotFound)
		return
	}
	(&piperArtifacts{p: l.p}).ServeDownload(w, r.WithContext(ctx), ref.ProjectID, runID, step, path)
}

func (l *localMemberClient) DoProjectRequest(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, req projectclient.Request) (projectclient.Response, error) {
	if req.Path == "" || !strings.HasPrefix(req.Path, "/") || strings.Contains(req.Path, "..") {
		return projectclient.Response{}, fmt.Errorf("projectclient: invalid project-relative path %q", req.Path)
	}
	if known, err := l.requireExecutionProject(ctx, ref.ProjectID); err != nil {
		return projectclient.Response{}, err
	} else if !known {
		return projectclient.Response{Status: http.StatusNotFound, Body: []byte(`{"error":"project not found"}`), Header: http.Header{"Content-Type": []string{"application/json"}}}, nil
	}
	var mutation *projectclient.Mutation
	key := http.Header(req.Header).Get("Idempotency-Key")
	if key != "" && req.Method != http.MethodGet && req.Method != http.MethodHead && l.p.repos.ProjectMutation != nil {
		hashPayload, err := json.Marshal(struct {
			Method, Path, Query string
			Body                []byte
		}{req.Method, req.Path, req.RawQuery, req.Body})
		if err != nil {
			return projectclient.Response{}, err
		}
		sum := sha256.Sum256(hashPayload)
		mutation = &projectclient.Mutation{ProjectID: ref.ProjectID, Key: key, RequestHash: base64.RawURLEncoding.EncodeToString(sum[:]), CreatedAt: time.Now().UTC()}
		existing, claimed, err := l.p.repos.ProjectMutation.Claim(ctx, mutation)
		if err != nil {
			return projectclient.Response{}, err
		}
		if existing.RequestHash != mutation.RequestHash {
			return projectclient.Response{Status: http.StatusConflict, Body: []byte(`{"error":"idempotency key was already used for a different request"}`), Header: http.Header{"Content-Type": []string{"application/json"}}}, nil
		}
		if !claimed {
			if !existing.Completed {
				return projectclient.Response{Status: http.StatusConflict, Body: []byte(`{"error":"request is already in progress or its outcome is unknown; retry later or reconcile before issuing a new mutation"}`), Header: http.Header{"Content-Type": []string{"application/json"}}}, nil
			}
			var headers http.Header
			_ = json.Unmarshal(existing.HeaderJSON, &headers)
			return projectclient.Response{Status: existing.Status, Header: headers, Body: existing.Body}, nil
		}
	}
	target := "/projects/" + url.PathEscape(ref.ProjectID) + req.Path
	if req.RawQuery != "" {
		target += "?" + req.RawQuery
	}
	httpReq := httptest.NewRequestWithContext(ctx, req.Method, target, bytes.NewReader(req.Body))
	for name, values := range req.Header {
		for _, value := range values {
			httpReq.Header.Add(name, value)
		}
	}
	projectCtx := project.Context{ID: ref.ProjectID, OwnerMemberID: ref.MemberID, Role: auth.Role}
	httpCtx := project.WithContext(httpReq.Context(), projectCtx)
	if auth.ActorID != "" {
		httpCtx = security.WithIdentity(httpCtx, &security.Identity{ID: auth.ActorID})
	}
	httpReq = httpReq.WithContext(httpCtx)
	recorder := httptest.NewRecorder()
	l.projectHandler.ServeHTTP(recorder, httpReq)
	response := projectclient.Response{
		Status: recorder.Code,
		Header: recorder.Header().Clone(),
		Body:   append([]byte(nil), recorder.Body.Bytes()...),
	}
	if mutation != nil {
		mutation.Status = response.Status
		mutation.Body = append([]byte(nil), response.Body...)
		mutation.Completed = true
		mutation.HeaderJSON, _ = json.Marshal(response.Header)
		completeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := l.p.repos.ProjectMutation.Complete(completeCtx, mutation); err != nil {
			// The mutation itself already succeeded (response was built
			// above); only its idempotency record failed to persist. Return
			// the real result instead of hiding it behind this error - the
			// claim row stays reclaimable (see projectclient.StaleClaimWindow)
			// so a same-key retry can still complete it later.
			slog.Warn("project mutation completed but idempotency record failed to persist", "project_id", ref.ProjectID, "key", key, "err", err)
		}
	}
	return response, nil
}

func (l *localMemberClient) ServeProjectHTTP(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, w http.ResponseWriter, req *http.Request) error {
	if known, err := l.requireExecutionProject(ctx, ref.ProjectID); err != nil {
		return err
	} else if !known {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"project not found"}`))
		return nil
	}
	clone := req.Clone(ctx)
	urlCopy := *clone.URL
	clone.URL = &urlCopy
	if strings.HasPrefix(clone.URL.Path, "/api/projects/") {
		clone.URL.Path = strings.TrimPrefix(clone.URL.Path, "/api")
	}
	projectCtx := project.Context{ID: ref.ProjectID, OwnerMemberID: ref.MemberID, Role: auth.Role}
	httpCtx := project.WithContext(clone.Context(), projectCtx)
	if auth.ActorID != "" {
		httpCtx = security.WithIdentity(httpCtx, &security.Identity{ID: auth.ActorID})
	}
	clone = clone.WithContext(httpCtx)
	l.projectHandler.ServeHTTP(w, clone)
	return nil
}

// requireExecutionProject answers whether this Member has a row for
// projectID. The owner's row exists before the Home lists the project
// (CreateProject), so a project this Member does not know answers 404.
func (l *localMemberClient) requireExecutionProject(ctx context.Context, projectID string) (bool, error) {
	value, err := l.p.repos.Project.Get(ctx, projectID)
	return value != nil, err
}

var _ memberclient.Client = (*localMemberClient)(nil)
var _ projectclient.Client = (*localMemberClient)(nil)
var _ projectclient.StreamClient = (*localMemberClient)(nil)
