package execplane

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/loykin/piper/internal/access"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/runlifecycle"
)

// isBlobRoute reports whether fullPath is one of the artifact-transfer routes
// that must use httpx.MaxBlobRequestBodyBytes instead of the JSON-API
// default. Matched by suffix: the store route lives on the workload router
// and ".../uploads" (create) on the Member project router (behind
// /projects/:project_id, no /api prefix).
func isBlobRoute(fullPath string) bool {
	return access.IsStoreRoute(fullPath) ||
		strings.HasSuffix(fullPath, "/projects/:project_id/uploads")
}

// DefaultWorkloadAddr is the workload listener's bind address
// (runtime.workload_addr) when none is configured.
const DefaultWorkloadAddr = ":8081"

// ServeWorkload serves only the execution plane's workload listener
// (WorkloadHandler: /store for docker and k8s, /metrics, /health) on
// runtime.workload_addr, with server.tls. The bundled process runs it beside
// the control listener; a Member runs it alone. Its own docker containers
// and k8s pods reach its own store through runtime.workload_url, which
// points here, with tokens from its own workload_key
// (docs/design/control-execution-split.md §3). It exposes no user API or UI.
func (p *App) ServeWorkload(ctx context.Context) error {
	addr := p.cfg.Runtime.WorkloadAddr
	if addr == "" {
		addr = DefaultWorkloadAddr
	}
	return httpx.ListenAndServe(ctx, "workload", addr, p.cfg.Server.TLS, p.WorkloadHandler())
}

// WorkloadHandler returns the workload router (/store for docker and k8s,
// /metrics, /health) for embedders that run their own http.Server. Nothing
// else is mounted on it: no /api, no UI, no project proxy.
func (p *App) WorkloadHandler() http.Handler {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(httpx.LimitRequestBody(httpx.MaxRequestBodyBytes, isBlobRoute))
	r.Use(httpx.PrometheusMetrics())
	// Baremetal steps use the store directly, so it has no /store.
	if p.cfg.Runtime.Type == RuntimeDocker || p.cfg.Runtime.Type == RuntimeK8s {
		p.access.RegisterStore(r)
	}
	httpx.RegisterHealth(r)
	r.GET("/metrics", httpx.MetricsAuth(p.cfg.Server.MetricsToken), p.newMetricsHandler())
	return r
}

// StartRun is the exported entry point for creating a run from the HTTP API.
func (p *App) StartRun(ctx context.Context, yaml string, params map[string]any, vars BuiltinVars) (string, error) {
	return p.runs.StartRunFromAPI(ctx, runlifecycle.RunRequest{YAML: yaml, Params: params, Vars: vars})
}

// CancelRun cancels a queued or running run.
func (p *App) CancelRun(ctx context.Context, projectID, runID string) error {
	return p.runs.CancelRun(ctx, projectID, runID)
}

// RerunRun re-executes a run, optionally limiting to failed steps only.
func (p *App) RerunRun(ctx context.Context, projectID, runID string, failedOnly bool) (string, error) {
	return p.runs.RerunRun(ctx, projectID, runID, failedOnly)
}

// RetryStep retries a single failed step within a run.
func (p *App) RetryStep(ctx context.Context, projectID, runID, stepName string) (string, error) {
	return p.runs.RetryStep(ctx, projectID, runID, stepName)
}

// BackfillSchedule creates runs for every cron tick a schedule would have
// fired in [from, to).
func (p *App) BackfillSchedule(ctx context.Context, projectID, id string, from, to time.Time) ([]string, error) {
	return p.runs.BackfillSchedule(ctx, projectID, id, from, to)
}

// metricsCacheTTL bounds how long piperCollector.Collect reuses a
// previously computed run-status/duration snapshot before it issues a fresh
// ListRunsAcrossProjects query. ListRunsAcrossProjects does an unfiltered
// fetch of every run across every project, so without this cache Prometheus
// would trigger that full scan on every single scrape (typically every
// 15-30s) for the life of the server, and any burst of near-simultaneous
// requests (multiple scrapers/retries, or even promhttp's own Register-time
// Describe-by-Collect call racing the Gather-time Collect call within one
// request) would each trigger their own copy of it.
//
// 12s sits below a typical scrape interval's low end (15s), so a single
// slow scrape is never served a snapshot that's stale for a full interval,
// while still being long enough to absorb bursts of near-simultaneous
// requests landing close together.
const metricsCacheTTL = 12 * time.Second

// runMetricsSnapshot holds the pre-computed values piperCollector.Collect
// emits as piper_runs_total / piper_run_duration_seconds. Kept separate
// from the prometheus.Metric plumbing so it can be cached and replayed
// as-is by runSnapshot.
type runMetricsSnapshot struct {
	counts               map[string]int
	totalDurationSeconds float64
	completed            int
}

type piperCollector struct {
	p *App

	// mu guards cached/cachedAt below. prometheus.Collector.Collect must be
	// safe for concurrent calls (Prometheus can scrape concurrently, and a
	// single request already calls Collect twice — once via Register's
	// Describe-by-Collect, once via the real Gather), so the cache
	// read/refresh below is a critical section rather than a bare shared
	// variable.
	mu       sync.Mutex
	cached   runMetricsSnapshot
	cachedAt time.Time
}

func (c *piperCollector) Describe(ch chan<- *prometheus.Desc) {
	prometheus.DescribeByCollect(c, ch)
}

// runSnapshot returns the cached run-status/duration snapshot, refreshing it
// via ListRunsAcrossProjects only when the cache is empty or older than
// metricsCacheTTL. A caller that arrives while a refresh is already in
// flight blocks on mu and then reuses whatever that refresh produced, so a
// burst of concurrent Collect calls still only issues one query.
func (c *piperCollector) runSnapshot(ctx context.Context) (runMetricsSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if time.Since(c.cachedAt) < metricsCacheTTL {
		return c.cached, nil
	}

	runs, err := c.p.runs.ListRunsAcrossProjects(ctx, run.RunFilter{})
	if err != nil {
		// Leave cached/cachedAt untouched: cachedAt is already stale (that's
		// why we're here), so the next Collect call retries immediately
		// instead of being stuck on a failed refresh.
		return runMetricsSnapshot{}, err
	}

	snap := runMetricsSnapshot{counts: map[string]int{}}
	for _, item := range runs {
		snap.counts[item.Status]++
		if item.EndedAt != nil {
			snap.totalDurationSeconds += item.EndedAt.Sub(item.StartedAt).Seconds()
			snap.completed++
		}
	}
	c.cached = snap
	c.cachedAt = time.Now()
	return snap, nil
}

func (c *piperCollector) Collect(ch chan<- prometheus.Metric) {
	snap, err := c.runSnapshot(context.Background())
	if err != nil {
		slog.Error("collect piper metrics", "err", err)
		return
	}
	runDesc := prometheus.NewDesc("piper_runs_total", "Stored Piper runs by status.", []string{"status"}, nil)
	for runStatus, count := range snap.counts {
		ch <- prometheus.MustNewConstMetric(runDesc, prometheus.GaugeValue, float64(count), runStatus)
	}
	durationDesc := prometheus.NewDesc("piper_run_duration_seconds", "Completed Piper run duration.", nil, nil)
	ch <- prometheus.MustNewConstSummary(
		durationDesc,
		uint64(snap.completed),
		snap.totalDurationSeconds,
		map[float64]float64{},
	)
	stats := c.p.queue.Stats()
	ch <- prometheus.MustNewConstMetric(prometheus.NewDesc("piper_queue_runs", "Runs held by the in-memory queue.", nil, nil), prometheus.GaugeValue, float64(stats.Runs))
	taskDesc := prometheus.NewDesc("piper_queue_tasks", "Queued tasks by status.", []string{"status"}, nil)
	ch <- prometheus.MustNewConstMetric(taskDesc, prometheus.GaugeValue, float64(stats.Pending), "pending")
	ch <- prometheus.MustNewConstMetric(taskDesc, prometheus.GaugeValue, float64(stats.Ready), "ready")
	ch <- prometheus.MustNewConstMetric(taskDesc, prometheus.GaugeValue, float64(stats.Running), "running")
}

// newMetricsHandler returns a gin.HandlerFunc bound to one long-lived
// piperCollector, rather than constructing a fresh collector per request as
// before — that would reset runSnapshot's cache on every scrape and defeat
// its purpose. The collector's lifetime is tied to the workload router build
// (WorkloadHandler), which is built once per ServeWorkload or once per
// embedder call to WorkloadHandler.
func (p *App) newMetricsHandler() gin.HandlerFunc {
	collector := &piperCollector{p: p}
	return func(c *gin.Context) {
		registry := prometheus.NewPedanticRegistry()
		if err := registry.Register(collector); err != nil {
			httpx.InternalError(c, err)
			return
		}
		gatherers := prometheus.Gatherers{prometheus.DefaultGatherer, registry}
		promhttp.HandlerFor(gatherers, promhttp.HandlerOpts{}).ServeHTTP(c.Writer, c.Request)
	}
}

// ── piperRunHooks — bridges Hooks into run.RunHooks ──────────────────────────

type piperRunHooks struct {
	p *App
}

func (h *piperRunHooks) BeforeListRuns(ctx context.Context, r *http.Request) (run.RunFilter, error) {
	f, err := h.p.cfg.Hooks.callBeforeListRuns(ctx, r)
	return run.RunFilter{PipelineName: f.PipelineName}, err
}

func (h *piperRunHooks) BeforeCreateRun(ctx context.Context, r *http.Request, yaml string) error {
	return h.p.cfg.Hooks.callBeforeCreateRun(ctx, r, yaml)
}

func (h *piperRunHooks) BeforeGetRun(ctx context.Context, r *http.Request, id string) error {
	return h.p.cfg.Hooks.callBeforeGetRun(ctx, r, id)
}

func (h *piperRunHooks) BeforeGetLogs(ctx context.Context, r *http.Request, runID, step string) error {
	return h.p.cfg.Hooks.callBeforeGetLogs(ctx, r, runID, step)
}

// ── piperArtifacts — a run's artifacts in the store ──────────────────────────

type piperArtifacts struct {
	p *App
}

func (a *piperArtifacts) List(ctx context.Context, projectID, runID string) ([]any, error) {
	if objectkey.CheckSegment(projectID) != nil || objectkey.CheckSegment(runID) != nil {
		return nil, run.ErrNotFound
	}
	result, err := listArtifactsStore(ctx, a.p.store, projectID, runID)
	if err != nil {
		return nil, err
	}

	// Enrich artifact entries with viewer type hints from the pipeline YAML.
	typeHints := a.artifactTypeHints(ctx, projectID, runID)
	for i := range result {
		for j := range result[i].Artifacts {
			key := result[i].Step + "/" + result[i].Artifacts[j].Name
			if t, ok := typeHints[key]; ok {
				result[i].Artifacts[j].Type = t
			}
		}
	}

	out := make([]any, len(result))
	for i, v := range result {
		out[i] = v
	}
	return out, nil
}

// artifactTypeHints parses the run's stored pipeline YAML and returns a map of
// "stepName/artifactName" → viewer type for all outputs that declare a type.
func (a *piperArtifacts) artifactTypeHints(ctx context.Context, projectID, runID string) map[string]string {
	r, err := a.p.repos.Run.Get(ctx, projectID, runID)
	if err != nil || r == nil || r.PipelineYAML == "" {
		return nil
	}
	pl, err := a.p.Parse([]byte(r.PipelineYAML))
	if err != nil {
		return nil
	}
	hints := make(map[string]string)
	for _, step := range pl.Spec.Steps {
		for _, out := range step.Outputs {
			if out.Type != "" {
				hints[step.Name+"/"+out.Name] = out.Type
			}
		}
	}
	return hints
}

// ServeDownload streams one file of a run artifact of projectID. The
// project is part of the key, so another project's run id finds nothing
// here; callers check the run first (the run handler's downloadArtifact).
func (a *piperArtifacts) ServeDownload(w http.ResponseWriter, r *http.Request, projectID, runID, step, rest string) {
	for _, seg := range []string{projectID, runID, step} {
		if objectkey.CheckSegment(seg) != nil {
			http.Error(w, "artifact not found", http.StatusNotFound)
			return
		}
	}
	if containsDotDot(rest) {
		http.Error(w, "invalid path", http.StatusBadRequest)
		return
	}
	artifactName, _, _ := strings.Cut(rest, "/")
	if objectkey.CheckSegment(artifactName) != nil {
		http.Error(w, "artifact not found", http.StatusNotFound)
		return
	}
	downloadArtifactStore(w, r, a.p.store, projectID, runID, step, rest)
}
