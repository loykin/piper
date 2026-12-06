package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/access"
	iagent "github.com/loykin/piper/internal/agent"
	ialerting "github.com/loykin/piper/internal/alerting"
	"github.com/loykin/piper/internal/artifact"
	"github.com/loykin/piper/internal/event"
	"github.com/loykin/piper/internal/logsink"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipelinedispatch"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/queue"
	"github.com/loykin/piper/internal/redact"
	"github.com/loykin/piper/internal/retention"
	"github.com/loykin/piper/internal/runlifecycle"
	ischeduler "github.com/loykin/piper/internal/scheduler"
	"github.com/loykin/piper/pkg/alerting"
	"github.com/loykin/piper/pkg/credential"
	"github.com/loykin/piper/pkg/federation"
	"github.com/loykin/piper/pkg/integration/mlflow"
	"github.com/loykin/piper/pkg/integration/outbox"
	"github.com/loykin/piper/pkg/notebook"
	"github.com/loykin/piper/pkg/notebook/execution"
	notebookmcp "github.com/loykin/piper/pkg/notebook/execution/mcp"
	"github.com/loykin/piper/pkg/pipeline"
	"github.com/loykin/piper/pkg/pipeline/run"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/serving"
	"github.com/loykin/piper/pkg/statsstore"
	"github.com/loykin/piper/pkg/storage"
	"github.com/loykin/piper/pkg/viewer"
	viewerhtml "github.com/loykin/piper/pkg/viewer/driver/html"
	viewertb "github.com/loykin/piper/pkg/viewer/driver/tensorboard"

	storemod "github.com/loykin/piper/internal/store"
)

// notebookLocalRuntimeID is the fixed identity used by the in-process
// notebook direct-runtime driver (docker/baremetal), matching the
// localDockerRuntimeID/localBaremetalRuntimeID convention already used by
// internal/pipelinedispatch for pipeline direct-runtime.
const notebookLocalRuntimeID = "piper-notebook-runtime"

// servingLocalRuntimeID is the equivalent fixed identity for the in-process
// serving direct-runtime driver.
const servingLocalRuntimeID = "piper-serving-runtime"

// notebookK8sLocalRuntimeID is the fixed identity for the in-process K8s
// notebook direct-runtime driver — distinct from notebookLocalRuntimeID
// (docker/baremetal) even though only one is ever active per Piper
// instance, matching internal/pipelinedispatch's per-infra constant convention.
const notebookK8sLocalRuntimeID = "piper-notebook-k8s-runtime"

// servingK8sLocalRuntimeID is the equivalent fixed identity for the
// in-process K8s serving direct-runtime driver.
const servingK8sLocalRuntimeID = "piper-serving-k8s-runtime"

// defaultK8sJobTTLAfterFinishedSeconds is the fallback applied when
// runtime.k8s.ttl_after_finished is left unset, so completed pipeline Jobs
// don't accumulate in the cluster forever by default (24h).
const defaultK8sJobTTLAfterFinishedSeconds int32 = 24 * 60 * 60

// servingBundle groups the serving manager and proxy together.
type servingBundle struct {
	manager *serving.Manager
	proxy   *serving.Proxy
}

// App is the composed Piper server: store, queue, runtimes, schedulers and
// the HTTP API. The root package's piper.Piper is the public facade over it.
type App struct {
	cfg                Config
	ctx                context.Context          // cancelled on Close; passed to background goroutines and hooks
	control            *storemod.ControlRepos   // control plane only; nil when ExecutionOnly
	repos              *storemod.ExecutionRepos // execution plane
	stats              *statsstore.Store
	queue              *queue.Queue
	serving            servingBundle
	notebookManager    *notebook.Manager
	notebookExecutions *execution.Service       // docs/design/jupyter-mcp-execution.md Phase 1: Kernel session / NotebookExecution domain service
	notebookMCP        *notebookmcp.Handler     // docs/design/jupyter-mcp-execution.md Phase 2: read-only MCP endpoint over notebookExecutions; nil unless cfg.MCP.Enabled and notebookExecutions is available
	viewers            *viewer.Manager          // the one viewer manager: HTTP handlers, TTL cleanup and project delete share it
	nbWorkspace        notebook.WorkspaceReader // reads a notebook volume's live workspace files, for pipeline template snapshotting
	store              storage.Store
	credentials        *credential.Store
	alerts             *alerting.Service
	alertEngine        *ialerting.Engine
	federationSvc      *federation.Service
	storageURL         string             // resolved storage URL (settings report, baremetal step access)
	access             *access.Planner    // planAccess owner: step access, project tokens, /store
	resolver           *artifact.Resolver // serving model resolver
	backend            pipelinedispatch.ExecutionBackend
	events             *event.Hub
	scheduler          *ischeduler.Scheduler
	startedAt          time.Time // wall-clock when New() ran; used for misfire detection
	runs               *runlifecycle.Manager
	retention          *retention.Runner    // scheduled from runCleanup; see New() for job registration
	mlflowClients      mlflow.ClientFactory // per-integration MLflow REST client factory; used by both the dispatcher (piper.go's New) and the Integrations REST handler's connection-test endpoint (member_project.go)

	stopCtx context.CancelFunc // cancels ctx on Close
	wg      sync.WaitGroup
}

// New builds an App from cfg and starts its background work.
func New(cfg Config) (*App, error) {
	def := DefaultConfig()
	if cfg.OutputDir == "" {
		cfg.OutputDir = def.OutputDir
	}
	// OutputDir must be absolute: workloads and drivers receive paths under
	// it. Resolving it once here, rather than expecting every downstream
	// consumer to know to do it, is what a relative output_dir (the common
	// case — see config/piper.yaml's default "./piper-data") requires to
	// work with every runtime.type.
	if abs, err := filepath.Abs(cfg.OutputDir); err != nil {
		return nil, fmt.Errorf("resolve output dir: %w", err)
	} else {
		cfg.OutputDir = abs
	}
	if cfg.Server.Addr == "" {
		cfg.Server.Addr = def.Server.Addr
	}
	if cfg.Schedule.MisfirePolicy == "" {
		cfg.Schedule.MisfirePolicy = def.Schedule.MisfirePolicy
	}
	if cfg.Schedule.MisfireGracePeriod == 0 {
		cfg.Schedule.MisfireGracePeriod = def.Schedule.MisfireGracePeriod
	}
	if cfg.Stats.Spool == (StatsSpoolConfig{}) {
		cfg.Stats.Spool = def.Stats.Spool
	}
	if cfg.Stats.Logs == (StatsBackendConfig{}) {
		cfg.Stats.Logs = def.Stats.Logs
	}
	if cfg.Stats.Metrics == (StatsBackendConfig{}) {
		cfg.Stats.Metrics = def.Stats.Metrics
	}
	if cfg.Runtime.Type == RuntimeK8s && cfg.Runtime.K8s.TTLAfterFinished == nil {
		// Unset (nil) means "not configured", not "operator wants Jobs kept
		// forever" — default to auto-cleanup so completed Jobs/Pods don't
		// accumulate in the cluster indefinitely. An operator who explicitly
		// wants no TTL can still set ttl_after_finished: 0, which is
		// distinct from nil and is respected as-is by the k8s launcher
		// (see k8slauncher.Launcher.buildJob).
		ttl := defaultK8sJobTTLAfterFinishedSeconds
		cfg.Runtime.K8s.TTLAfterFinished = &ttl
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	if err := os.MkdirAll(cfg.OutputDir, 0755); err != nil {
		return nil, fmt.Errorf("create output dir: %w", err)
	}

	repos, err := storemod.OpenExecution(planeDB(cfg.DB.Execution, cfg.OutputDir, "execution.db"))
	if err != nil {
		return nil, fmt.Errorf("open execution store: %w", err)
	}
	var control *storemod.ControlRepos
	if !cfg.ExecutionOnly {
		control, err = storemod.OpenControl(planeDB(cfg.DB.Control, cfg.OutputDir, "control.db"))
		if err != nil {
			_ = repos.Close()
			return nil, fmt.Errorf("open control store: %w", err)
		}
	}
	// Every error return below closes repos itself; the control store is
	// closed here unless New succeeds.
	started := false
	defer func() {
		if !started && control != nil {
			_ = control.Close()
		}
	}()
	repos.Mlflow.SetSSRFPolicy(mlflow.SSRFPolicy{
		AllowInsecureHTTP: cfg.Integrations.Mlflow.AllowInsecureHTTP,
		AllowedHosts:      cfg.Integrations.Mlflow.AllowedHosts,
		AllowedCIDRs:      cfg.Integrations.Mlflow.AllowedCIDRs,
	})
	// The reserved system project is an execution-plane seed: it owns
	// system-scoped credentials and has no directory entry.
	if err := repos.Project.Create(context.Background(), project.SystemID); err != nil {
		_ = repos.Close()
		return nil, fmt.Errorf("ensure system project: %w", err)
	}
	secretKey := cfg.Server.SecretEncryptionKey
	if secretKey == "" {
		if !cfg.Server.AllowInsecureDevKey {
			_ = repos.Close()
			return nil, fmt.Errorf("server.secret_encryption_key is required; set server.allow_insecure_dev_key=true only for local development")
		}
		secretKey = "pbkdf2:piper-dev-insecure-key-change-in-production"
		slog.Warn("server.secret_encryption_key is not set — using an insecure dev key because server.allow_insecure_dev_key=true")
	}
	credentialStore, err := credential.NewStore(repos.Credential, secretKey)
	if err != nil {
		_ = repos.Close()
		return nil, fmt.Errorf("create credential store: %w", err)
	}
	spoolDir := cfg.Stats.Spool.Dir
	if spoolDir == "" {
		spoolDir = filepath.Join(cfg.OutputDir, "stats-spool")
	}
	statsFallback := statsstore.Fallback{Logs: repos.Stats, Metrics: repos.Stats, Capabilities: repos.Stats.Capabilities()}
	stats, err := statsstore.Open(statsstore.Config{
		SpoolDir: spoolDir, SpoolMaxBytes: cfg.Stats.Spool.MaxBytes,
		Logs:    statsstore.BackendConfig{URL: cfg.Stats.Logs.URL, CredentialRef: cfg.Stats.Logs.CredentialRef, Retention: cfg.Stats.Logs.Retention, ManageRetention: cfg.Stats.Logs.ManageRetention},
		Metrics: statsstore.BackendConfig{URL: cfg.Stats.Metrics.URL, CredentialRef: cfg.Stats.Metrics.CredentialRef, Retention: cfg.Stats.Metrics.Retention, ManageRetention: cfg.Stats.Metrics.ManageRetention},
		Resolve: func(ctx context.Context, ref string) (map[string]string, error) {
			value, resolveErr := credentialStore.Resolve(ctx, project.SystemID, ref)
			return value.Data, resolveErr
		},
	}, statsFallback)
	if err != nil {
		if !errors.Is(err, statsstore.ErrCredentialUnresolved) {
			_ = repos.Close()
			return nil, fmt.Errorf("open statistics store: %w", err)
		}
		// The stats backend's credential_ref is configured but the
		// credential row itself is gone — typically a DB/PVC recovery that
		// restored an older snapshot than the config on disk. Refusing to
		// start here would be a dead end: there is no running server left
		// to log into and recreate the missing credential through. Start
		// with statistics degraded (writes still land in the local
		// database) instead, and surface the failure through the same
		// Capabilities/Health API a live backend outage already uses. An
		// admin can now log in and recreate the missing credential via
		// POST /api/system/credentials (see AK write-up,
		// docs/design/log-metric-storage-backend.md §4) — a plain restart after
		// that picks it back up on the next Open, rather than the previous
		// ConfigMap-edit-and-rollout dance needed just to get a server
		// running at all.
		slog.Warn("stats backend credential could not be resolved — starting with statistics degraded instead of refusing to start", "err", err)
		stats = statsstore.NewDegradedStore(statsFallback, err.Error())
	}
	if cfg.Auth.Factory != nil {
		authConfig, err := cfg.Auth.Factory(AuthDependencies{
			DB:            control.DB(),
			Driver:        control.Driver(),
			SecureCookies: cfg.Server.TLS.Enabled,
			Executor:      control.Executor(),
		})
		if err != nil {
			_ = stats.Close()
			_ = repos.Close()
			return nil, fmt.Errorf("create auth capabilities: %w", err)
		}
		if authConfig.Factory != nil {
			_ = stats.Close()
			_ = repos.Close()
			return nil, fmt.Errorf("create auth capabilities: nested factory is not allowed")
		}
		cfg.Auth = authConfig
		if err := cfg.Validate(); err != nil {
			_ = stats.Close()
			_ = repos.Close()
			return nil, err
		}
	}
	servingRuntime, err := composeServingRuntime(cfg, repos, stats, credentialStore)
	if err != nil {
		_ = stats.Close()
		_ = repos.Close()
		return nil, err
	}
	notebookRuntime, err := composeNotebookRuntime(cfg, repos, stats, credentialStore)
	if err != nil {
		_ = stats.Close()
		_ = repos.Close()
		return nil, err
	}
	bgCtx, stopFn := context.WithCancel(context.Background())
	q := queue.NewQueue(bgCtx, repos.Run, repos.Step)
	if cfg.Queue.MaxAttempts > 0 || cfg.Queue.RetryDelay > 0 {
		q.SetRetryPolicy(cfg.Queue.MaxAttempts, cfg.Queue.RetryDelay)
	}
	q.SetRecoveryGracePeriod(cfg.Queue.RecoveryGrace)

	p := &App{
		cfg:         cfg,
		ctx:         bgCtx,
		control:     control,
		repos:       repos,
		stats:       stats,
		credentials: credentialStore,
		queue:       q,
		serving: servingBundle{
			manager: servingRuntime.manager,
			proxy:   serving.NewProxy(repos.Serving),
		},
		notebookManager: notebookRuntime.manager,
		nbWorkspace:     notebookRuntime.workspace,
		stopCtx:         stopFn,
		events:          event.NewHub(),
	}
	if control != nil {
		p.federationSvc = federation.NewService(control.Federation)
		if err := p.ensureDefaultProject(context.Background()); err != nil {
			stopFn()
			_ = stats.Close()
			_ = repos.Close()
			return nil, fmt.Errorf("ensure default project: %w", err)
		}
	}
	// Registered here (as opposed to inline in pkg/credential) so the
	// generic credential package stays free of any specific consumer's
	// knowledge — this closure is Piper's own storage-config awareness.
	// Checked against the configured (booted) CredentialRef — deleting it
	// would break credential resolution for the running store and the next
	// restart alike. See ErrInUse's doc comment.
	credentialStore.AddInUseChecker(func(_ context.Context, projectID, name string) (string, bool) {
		if projectID != project.SystemID {
			return "", false
		}
		if strings.TrimSpace(p.cfg.Storage.CredentialRef) == name {
			return "referenced by the running server's storage.credentialRef", true
		}
		return "", false
	})
	credentialStore.AddInUseChecker(func(ctx context.Context, projectID, name string) (string, bool) {
		if repos.Mlflow == nil || projectID == project.SystemID {
			return "", false
		}
		integrations, err := repos.Mlflow.ListIntegrations(ctx, projectID, 0, 0)
		if err != nil {
			// Fail closed: deleting a possibly-used secret is less recoverable
			// than asking the operator to retry after a repository failure.
			return "MLflow integration references could not be checked", true
		}
		for _, integration := range integrations {
			if strings.TrimSpace(integration.CredentialRef) == name {
				return fmt.Sprintf("referenced by MLflow integration %q", integration.Name), true
			}
		}
		return "", false
	})
	// docs/design/jupyter-mcp-execution.md Phase 1. bgCtx (== p.ctx) is passed
	// explicitly rather than reading p.ctx back off the struct: execution
	// runs asynchronously in goroutines that must outlive any single HTTP
	// request and must observe Close()'s cancellation the same way every
	// other background component here does (see NewService's doc comment).
	executionLimits := execution.Limits{
		MaxRunningPerNotebook: cfg.NotebookExecution.MaxRunningPerNotebook,
		MaxKernelsPerNotebook: cfg.NotebookExecution.MaxKernelsPerNotebook,
		MaxQueuedPerProject:   cfg.NotebookExecution.MaxQueuedPerProject,
		KernelIdleTTL:         cfg.NotebookExecution.KernelIdleTTL,
		CellTimeout:           cfg.NotebookExecution.CellTimeout,
		ExecutionTimeout:      cfg.NotebookExecution.ExecutionTimeout,
		InlineOutputBytes:     cfg.NotebookExecution.InlineOutputBytes,
		FileReadBytes:         cfg.NotebookExecution.FileReadBytes,
	}
	p.notebookExecutions = execution.NewService(bgCtx, execution.Deps{
		Repo:          repos.NotebookExecution,
		Notebooks:     repos.Notebook,
		Gateway:       execution.NewGateway(),
		Events:        p.events,
		Limits:        executionLimits,
		PolicyDefault: cfg.NotebookExecution.MCPPolicy,
	})
	// docs/design/jupyter-mcp-execution.md Phase 2. Guarded by
	// cfg.MCP.Enabled (an operator must opt in explicitly, default off —
	// same convention as Integrations.Mlflow.Enabled).
	if cfg.MCP.Enabled {
		p.notebookMCP = notebookmcp.NewHandler(notebookmcp.Deps{
			Notebooks:  repos.Notebook,
			Executions: p.notebookExecutions,
		}, notebookmcp.Config{
			AllowedOrigins: cfg.MCP.AllowedOrigins,
			AllowedHosts:   cfg.MCP.AllowedHosts,
			SessionTTL:     cfg.MCP.SessionTTL,
		})
	}
	p.alertEngine = ialerting.NewEngine(repos.AlertRule, credentialStore)
	p.alerts = alerting.NewService(repos.AlertRule, credentialStore, p.alertEngine.Refresh)
	if err := p.alertEngine.Refresh(context.Background()); err != nil {
		stopFn()
		_ = stats.Close()
		_ = repos.Close()
		return nil, fmt.Errorf("load alert rules: %w", err)
	}
	storageURL := resolveStorageURL(cfg)
	if strings.TrimSpace(cfg.Storage.CredentialRef) != "" {
		injected, err := injectStorageCredential(context.Background(), credentialStore, storageURL, cfg.Storage.CredentialRef)
		if err != nil {
			_ = repos.Close()
			return nil, fmt.Errorf("resolve storage credential %q: %w", cfg.Storage.CredentialRef, err)
		}
		storageURL = injected
	}
	// The artifact store is required: every artifact read and write goes
	// through it, so the server does not start without one.
	st, err := storage.Open(storageURL, cfg.Storage.Token)
	if err != nil {
		stopFn()
		_ = stats.Close()
		_ = repos.Close()
		return nil, fmt.Errorf("open artifact store %s: %w", redactStorageURL(storageURL), err)
	}
	p.store = st
	p.storageURL = storageURL
	planner, err := access.New(access.Config{
		Runtime:     cfg.Runtime.Type,
		WorkloadURL: cfg.Runtime.WorkloadURL,
		Key:         []byte(cfg.Server.WorkloadKey),
		Store:       p.store,
		StoreURL:    p.storageURL,
		StoreToken:  cfg.Storage.Token,
		WorkRoot:    objectkey.WorkRoot(cfg.OutputDir),
		CacheRoot:   objectkey.CacheRoot(cfg.OutputDir),
		Projects:    repos.Project,
	})
	if err != nil {
		stopFn()
		_ = stats.Close()
		_ = repos.Close()
		return nil, err
	}
	p.access = planner
	if cfg.Runtime.Type == RuntimeBaremetal {
		slog.Warn("baremetal runtime: workloads run as the server's OS user; projects are not isolated from each other (ADR 0007)")
	}
	p.resolver = artifact.NewResolver(repos.Run, repos.Upload, p.store)
	p.viewers = viewer.NewManager(repos.Viewer, repos.Run, p.store)
	p.viewers.RegisterDriver(viewertb.New())
	p.viewers.RegisterDriver(viewerhtml.New())
	// startedAt is set before the scheduler exists so misfire detection works
	// on its first Add (see the scheduler wiring below).
	p.startedAt = time.Now().UTC()

	// MLflow tracking export (docs/design/mlflow-tracking-adapter.md, Phase 1):
	// resolve-per-integration Client factory (credential lookup +
	// SSRF-policy-bound HTTP client), the Exporter (outbox.Handler), and the
	// enqueue closure wired into runlifecycle.Deps below. None of this talks
	// to MLflow on this synchronous construction/request path — only the
	// Dispatcher goroutine started further down does, and only once an
	// event has actually been claimed (design doc section 4.3).
	mlflowSSRFPolicy := mlflow.SSRFPolicy{
		AllowInsecureHTTP: cfg.Integrations.Mlflow.AllowInsecureHTTP,
		AllowedHosts:      cfg.Integrations.Mlflow.AllowedHosts,
		AllowedCIDRs:      cfg.Integrations.Mlflow.AllowedCIDRs,
	}
	mlflowClients := func(ctx context.Context, integration *mlflow.MLflowIntegration) (mlflow.Client, error) {
		cred, err := credentialStore.ResolveMlflow(ctx, integration.ProjectID, integration.CredentialRef)
		if err != nil {
			return nil, err
		}
		return mlflow.NewHTTPClient(mlflow.HTTPClientConfig{
			TrackingURI: integration.TrackingURI,
			Token:       cred.Data["token"],
			Username:    cred.Data["username"],
			Password:    cred.Data["password"],
			CACertPEM:   cred.Data["ca_cert"],
			Policy:      mlflowSSRFPolicy,
			Timeout:     cfg.Integrations.Mlflow.RequestTimeout,
		})
	}
	p.mlflowClients = mlflowClients
	mlflowExporter := mlflow.NewExporter(repos.Mlflow, mlflowClients)
	enqueuePipelineCreated := func(ctx context.Context, r *run.Run, version int) error {
		var params map[string]any
		if r.ParamsJSON != "" {
			_ = json.Unmarshal([]byte(r.ParamsJSON), &params)
		}
		startTime := r.StartedAt
		if r.ScheduledAt != nil {
			startTime = *r.ScheduledAt
		}
		// Piper has no configured public base URL (see config.go) — this is
		// a relative API path, matching mlflow.PipelineRunCreatedPayload's
		// RunURL doc comment.
		runURL := fmt.Sprintf("/api/projects/%s/runs/%s", r.ProjectID, r.ID)
		return mlflow.EnqueuePipelineRunCreated(ctx, repos.Mlflow, repos.Outbox, r.ProjectID, r.ID, params, r.PipelineName, version, r.Experiment, r.CreatedBy, cfg.Runtime.Type, runURL, startTime)
	}
	enqueuePipelineFinished := func(ctx context.Context, projectID, runID, status string) {
		if err := mlflow.EnqueuePipelineRunFinished(ctx, repos.Mlflow, repos.Outbox, projectID, runID, status, time.Now().UTC()); err != nil {
			slog.Warn("mlflow export enqueue failed", "run_id", runID, "err", err)
		}
	}

	p.runs = runlifecycle.New(runlifecycle.Deps{
		RunRepo:                repos.Run,
		StepRepo:               repos.Step,
		ScheduleRepo:           repos.Schedule,
		SubmissionRepo:         repos.Submission,
		ProjectRepo:            repos.Project,
		ServingRepo:            repos.Serving,
		TemplateVersions:       repos.PipelineTemplate.Get,
		RunDeleter:             repos,
		Queue:                  q,
		Credentials:            credentialStore,
		Store:                  p.store,
		OutputDir:              cfg.OutputDir,
		RuntimeType:            cfg.Runtime.Type,
		RunTTL:                 cfg.Retention.RunTTL,
		ArtifactTTL:            cfg.Retention.ArtifactTTL,
		MisfirePolicy:          cfg.Schedule.MisfirePolicy,
		MisfireGracePeriod:     cfg.Schedule.MisfireGracePeriod,
		StartedAt:              p.startedAt,
		OnRunStart:             cfg.Hooks.OnRunStart,
		DeployService:          p.DeployService,
		DeleteArtifacts:        deleteArtifactsFromStore,
		DeleteWorkspace:        deleteRunWorkspace,
		EnqueuePipelineCreated: enqueuePipelineCreated,
	})

	p.retention = retention.NewRunner()
	p.retention.Register("runs", retention.JobFunc(p.runs.CleanupRetention))
	p.retention.Register("stats", retention.JobFunc(p.cleanupStats))
	p.retention.Register("notebook_history", retention.TTLPurge("notebook_history", cfg.Retention.NotebookHistoryTTL, repos.Notebook.PurgeHistoryBefore))
	p.retention.Register("service_history", retention.TTLPurge("service_history", cfg.Retention.ServiceHistoryTTL, repos.Serving.PurgeHistoryBefore))
	// Viewer TTL cleanup rides the same runner. It and MarkStaleFailed below
	// are execution-plane startup work, so they run wherever the execution
	// plane starts, a Member included, not only in the Home's Serve.
	p.retention.Register("viewer_expired", retention.JobFunc(p.viewers.CleanupExpired))

	backend, pipelineObserver, err := composePipelineRuntime(cfg, bgCtx, p.access, stats, q, p.events)
	if err != nil {
		stopFn()
		_ = repos.Close()
		return nil, fmt.Errorf("create %s pipeline runtime: %w", cfg.Runtime.Type, err)
	}
	p.SetBackend(backend)
	q.OnRunSuccess = p.runs.HandleRunSuccess
	// pipeline_run.finished (design doc section 7.4) is wired into
	// OnRunOutcome — queue.go's finalizeRunLocked fires this only after the
	// DB CAS committing the terminal status has already applied
	// (finalizeRunLocked's `applied` check), asynchronously via
	// appendEffect, so this is fully decoupled from the synchronous run
	// lifecycle path (design doc section 4.3) the same way the alerting/
	// OnRunEnd hooks below already are — composed into the same closure
	// rather than a second field on queue.Queue.
	q.OnRunOutcome = func(ctx context.Context, projectID, runID, status string, pl *pipeline.Pipeline) {
		enqueuePipelineFinished(ctx, projectID, runID, status)
		p.alertEngine.NotifyPipelineOutcome(ctx, projectID, runID, status, pl)
		if cfg.Hooks.OnRunEnd != nil {
			result, err := p.buildRunResult(ctx, projectID, runID)
			if err != nil {
				slog.Warn("build OnRunEnd result failed", "run_id", runID, "err", err)
				return
			}
			cfg.Hooks.OnRunEnd(project.WithContext(ctx, project.Context{ID: projectID}), runID, result)
		}
	}
	q.SetEventPublisher(p.events)
	p.serving.manager.SetEventPublisher(p.events)
	p.notebookManager.SetEventPublisher(p.events)
	done := p.alertEngine.Start(p.ctx, p.events)
	p.wg.Add(1)
	go func() { defer p.wg.Done(); <-done }()
	if cfg.Integrations.Mlflow.Enabled {
		dispatcherConcurrency := cfg.Integrations.Mlflow.DispatcherConcurrency
		// SQLite has no SKIP LOCKED equivalent; the outbox.Repository
		// contract (design doc section 6.3) requires concurrency 1 there
		// regardless of configured value — internal/store/sqlite's
		// ClaimBatch does a plain SELECT-then-UPDATE, not a locking claim.
		if repos.Driver() == "sqlite" {
			dispatcherConcurrency = 1
		}
		mlflowDispatcher := outbox.NewDispatcher(repos.Outbox, mlflowExporter, outbox.Config{
			Owner:                 "piper-" + uuid.NewString(),
			Concurrency:           dispatcherConcurrency,
			BatchSize:             cfg.Integrations.Mlflow.BatchSize,
			PollInterval:          cfg.Integrations.Mlflow.PollInterval,
			LeaseDuration:         cfg.Integrations.Mlflow.LeaseDuration,
			MaxAttemptsBeforeDead: cfg.Integrations.Mlflow.MaxAttemptsBeforeDead,
		})
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			mlflowDispatcher.Run(p.ctx)
		}()
	}
	p.runs.RecoverInterruptedRuns(context.Background())
	// Viewers left in starting/running by a previous process are failed.
	p.viewers.MarkStaleFailed(context.Background())
	if err := p.notebookExecutions.RecoverOnStartup(context.Background()); err != nil {
		slog.Warn("notebook execution recovery failed", "err", err)
	}
	if pipelineObserver != nil {
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			pipelineObserver.Observe(p.ctx)
		}()
	}
	if notebookRuntime.observer != nil {
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			notebookRuntime.observer.Observe(p.ctx)
		}()
	}
	if servingRuntime.observer != nil {
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			servingRuntime.observer.Observe(p.ctx)
		}()
	}

	// Start the in-memory scheduler and seed it from the DB.
	p.scheduler = ischeduler.New(p.runs.ScheduleFired)
	p.runs.SetScheduler(p.scheduler)
	p.scheduler.Start()
	if err := ischeduler.LoadFromRepo(context.Background(), p.repos.Schedule, p.scheduler); err != nil {
		slog.Warn("load schedules from repo failed", "err", err)
	}

	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		p.runCleanup(p.ctx)
	}()
	started = true
	return p, nil
}

// ensureDefaultProject seeds the bundled process's default project: the
// Local Member's own row first (CreateProject, the same path POST /projects
// takes), then the directory entry owned by member-local.
func (p *App) ensureDefaultProject(ctx context.Context) error {
	if err := p.CreateProject(ctx, project.DefaultID); err != nil {
		return err
	}
	existing, err := p.control.Directory.Get(ctx, project.DefaultID)
	if err != nil {
		return err
	}
	if existing != nil {
		return nil
	}
	return p.control.Directory.Create(ctx, &project.Project{
		ID:            project.DefaultID,
		Name:          "Default",
		Description:   "Default project",
		OwnerMemberID: project.LocalMemberID,
	})
}

// SyncFederationMembers reconciles Home's non-secret Member directory with
// the configured enrollment identities. Previously configured Members remain
// as disabled history records; all connections start offline after restart.
func (p *App) SyncFederationMembers(ctx context.Context, homeID string, memberIDs []string) error {
	return p.federationSvc.SyncMembers(ctx, homeID, memberIDs)
}

// SetFederationMemberConnected atomically updates the Member directory and
// appends its connection audit event.
func (p *App) SetFederationMemberConnected(ctx context.Context, homeID, memberID string, connected bool) error {
	return p.federationSvc.SetMemberConnected(ctx, homeID, memberID, connected)
}

// recoveryReconcileEvery bounds how often runCleanup's periodic pass re-runs
// recoverInterruptedRuns as a DB-truth reconciler (in addition to its one
// mandatory call at startup) — every recoveryReconcileEvery'th 15s tick, i.e.
// every 5 minutes. This is what closes the durability gap a permanently
// failed run-finalizing write would otherwise leave open indefinitely: a run
// whose terminal DB write exhausted all of persistWithRetry's attempts is
// gone from Queue.runs (so Cleanup's TTL sweep never sees it again) and
// would otherwise stay stuck non-terminal in the DB until the next process
// restart. recoverInterruptedRuns's IsTracking guard makes it safe to call
// repeatedly — it only acts on rows the DB says are still running but that
// this Queue instance is no longer actively tracking.
const recoveryReconcileEvery = 20

// runCleanup periodically reconciles workers and removes stuck queue entries.
func (p *App) runCleanup(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	var tick int
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tick++
			p.reconcileBackend(ctx)
			p.queue.Cleanup(ctx, 4*time.Hour)
			p.retention.Run(ctx)
			if tick%recoveryReconcileEvery == 0 {
				p.runs.RecoverInterruptedRuns(ctx)
			}
		}
	}
}

const statsRetentionBatch = 1000

// cleanupStats applies log/metric retention to the built-in database backend,
// strictly by the stats rows' own timestamps. It never consults run existence,
// RunTTL, or schedule max_runs. An external backend (stats.*.url) applies its
// own retention when it is opened.
func (p *App) cleanupStats(ctx context.Context) {
	now := time.Now().UTC()
	logs, metrics := p.cfg.Stats.Logs, p.cfg.Stats.Metrics
	if logs.URL == "" && logs.Retention > 0 && logs.ManageRetention {
		if _, err := p.repos.Stats.SweepLogs(ctx, now.Add(-logs.Retention), statsRetentionBatch); err != nil {
			slog.Warn("stats log retention sweep failed", "err", err)
		}
	}
	if metrics.URL == "" && metrics.Retention > 0 && metrics.ManageRetention {
		if _, err := p.repos.Stats.SweepMetrics(ctx, now.Add(-metrics.Retention), statsRetentionBatch); err != nil {
			slog.Warn("stats metric retention sweep failed", "err", err)
		}
	}
}

type jobReconciler interface {
	ReconcileJobs(ctx context.Context, report func(context.Context, proto.TaskResult) error)
}

// localLogPushClient writes the batched log lines the runtime drivers push,
// and the PIPER_METRIC markers in them, to the installation's statistics
// store.
type localLogPushClient struct {
	stats  *statsstore.Store
	events event.Publisher
}

func (c localLogPushClient) SendPush(method string, payload any) error {
	if method != iagent.MethodLogAppend {
		return fmt.Errorf("local runtime: unsupported push method %q", method)
	}
	batch, ok := payload.(logsink.LogBatch)
	if !ok {
		return fmt.Errorf("local runtime: invalid log payload %T", payload)
	}
	lines := make([]statsstore.LogLine, 0, len(batch.Lines))
	var metricRows []statsstore.MetricPoint
	for _, line := range batch.Lines {
		lines = append(lines, statsstore.LogLine{
			ProjectID: batch.ProjectID,
			RunID:     batch.RunID,
			StepName:  batch.StepName,
			Ts:        line.Ts,
			Stream:    line.Stream,
			Line:      redact.String(line.Text),
		})
		if key, value, ok := parsePushedMetric(line.Text); ok {
			metricRows = append(metricRows, statsstore.MetricPoint{ProjectID: batch.ProjectID, RunID: batch.RunID, StepName: batch.StepName, Key: key, Value: value, Ts: line.Ts})
		}
	}
	if err := appendMetrics(context.Background(), c.stats, c.events, metricRows); err != nil {
		slog.Warn("metric append failed", "run_id", batch.RunID, "err", err)
	}
	if len(lines) == 0 {
		return nil
	}
	return c.stats.Logs.AppendLogs(context.Background(), lines)
}

// persistTaskMetrics writes a completed task's structured metrics (populated
// by the runner from the step's metrics file, see
// pkg/pipeline/worker/agent/runner.go's readFinalMetrics) to the metric
// store before the result reaches Queue.Complete.
func persistTaskMetrics(ctx context.Context, stats *statsstore.Store, publisher event.Publisher, result proto.TaskResult) {
	if len(result.Metrics) == 0 {
		return
	}
	runID, stepName, ok := strings.Cut(result.TaskID, ":")
	if !ok {
		return
	}
	now := time.Now().UTC()
	rows := make([]statsstore.MetricPoint, 0, len(result.Metrics))
	for key, value := range result.Metrics {
		rows = append(rows, statsstore.MetricPoint{ProjectID: result.ProjectID, RunID: runID, StepName: stepName, Key: key, Value: value, Ts: now})
	}
	if err := appendMetrics(ctx, stats, publisher, rows); err != nil {
		slog.Warn("pipeline metrics persist failed", "task_id", result.TaskID, "err", err)
	}
}

// appendMetrics redacts the metric keys, writes the points and publishes a
// metric.recorded event for each one written.
func appendMetrics(ctx context.Context, stats *statsstore.Store, publisher event.Publisher, rows []statsstore.MetricPoint) error {
	if len(rows) == 0 {
		return nil
	}
	for i := range rows {
		rows[i].Key = redact.String(rows[i].Key)
	}
	if err := stats.Metrics.AppendMetrics(ctx, rows); err != nil {
		return err
	}
	if publisher == nil {
		return nil
	}
	for _, row := range rows {
		publisher.Publish(event.New(row.ProjectID, "metric.recorded", map[string]any{"run_id": row.RunID, "step_name": row.StepName, "key": row.Key, "value": row.Value, "recorded_at": row.Ts}))
	}
	return nil
}

// parsePushedMetric extracts a PIPER_METRIC key=value marker from a log
// line, e.g. "PIPER_METRIC loss=0.312".
func parsePushedMetric(line string) (string, float64, bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "PIPER_METRIC ") {
		return "", 0, false
	}
	key, raw, ok := strings.Cut(strings.TrimSpace(strings.TrimPrefix(line, "PIPER_METRIC ")), "=")
	if !ok {
		return "", 0, false
	}
	value, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	key = strings.TrimSpace(key)
	return key, value, key != "" && err == nil
}

func (p *App) reconcileBackend(ctx context.Context) {
	reconciler, ok := p.backend.(jobReconciler)
	if !ok {
		return
	}
	reconciler.ReconcileJobs(ctx, func(ctx context.Context, result proto.TaskResult) error {
		return p.queue.Complete(ctx, result)
	})
}

// queueDrainGrace bounds how long Close waits for the queue's own in-flight
// goroutines (dispatch calls, fired timeout/retry/recovery-grace timers) to
// finish flushing before giving up and tearing down the DB out from under
// them anyway.
const queueDrainGrace = 20 * time.Second

// Close stops background goroutines and closes the store.
func (p *App) Close() error {
	p.scheduler.Stop()
	// Drain the queue's own goroutines *before* cancelling p.ctx (== the
	// queue's serverCtx) and closing the DB: several of them persist a
	// write using that same ctx/repos, and cutting either out from under a
	// goroutine that's mid-flush would silently drop the write. Bounded so a
	// goroutine that's genuinely stuck can't hang shutdown forever.
	drainCtx, cancel := context.WithTimeout(context.Background(), queueDrainGrace)
	defer cancel()
	if err := p.queue.Close(drainCtx); err != nil {
		slog.Warn("queue drain did not finish before shutdown grace expired", "err", err)
	}
	p.stopCtx() // cancel runCleanup and any pending dispatches — also cancels notebookExecutions' background context
	p.wg.Wait()
	// Wait for any in-flight NotebookExecution runs to observe the
	// cancellation above and unwind before the DB closes underneath them.
	// finishExecution itself always persists through a fresh
	// context.Background()-derived context (see service_run.go), so this is
	// purely about not racing repos.Close() with those writers, not about
	// giving them extra time to finish executing code.
	execShutdownCtx, execCancel := context.WithTimeout(context.Background(), queueDrainGrace)
	p.notebookExecutions.Shutdown(execShutdownCtx)
	execCancel()
	// DockerBackend holds a real Docker daemon client connection that must be
	// closed explicitly (unlike kubernetes.Interface, which needs no closing).
	if closer, ok := p.backend.(interface{ Close() error }); ok {
		_ = closer.Close()
	}
	var controlErr error
	if p.control != nil {
		controlErr = p.control.Close()
	}
	return errors.Join(p.stats.Close(), p.repos.Close(), controlErr)
}

// planeDB maps a plane's database block to the store's config; an empty
// SQLite path means the plane's default file under outputDir.
func planeDB(cfg DatabaseConfig, outputDir, defaultFile string) storemod.DBConfig {
	out := storemod.DBConfig{Driver: cfg.Driver, Path: cfg.Path, DSN: cfg.DSN}
	if (out.Driver == "" || out.Driver == "sqlite") && out.Path == "" {
		out.Path = filepath.Join(outputDir, defaultFile)
	}
	return out
}

// BuiltinVars holds system-injected variables propagated to every pipeline step.
// Exported here so external callers do not need to import internal/proto.
type BuiltinVars = proto.BuiltinVars

// RunOptions holds optional parameters for local pipeline execution.
type RunOptions struct {
	ProjectID string
	Vars      BuiltinVars    // system-injected builtin variables (e.g. ScheduledAt)
	Params    map[string]any // run-level params; override step-level YAML params at runtime
}

// RunFile runs a pipeline YAML file through the configured execution backend.
func (p *App) RunFile(ctx context.Context, path string) (*pipeline.RunResult, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return p.Run(ctx, data)
}

// Run runs a pipeline YAML through the configured execution backend.
func (p *App) Run(ctx context.Context, yamlBytes []byte) (*pipeline.RunResult, error) {
	return p.runWithConfiguredBackend(ctx, yamlBytes, RunOptions{})
}

// RunPipeline runs a parsed Pipeline through the configured execution backend.
func (p *App) RunPipeline(ctx context.Context, pl *pipeline.Pipeline) (*pipeline.RunResult, error) {
	return p.RunPipelineOpts(ctx, pl, RunOptions{})
}

// RunPipelineOpts runs a parsed Pipeline with options through the full dispatch stack.
func (p *App) RunPipelineOpts(ctx context.Context, pl *pipeline.Pipeline, opts RunOptions) (*pipeline.RunResult, error) {
	data, err := pipeline.Marshal(pl)
	if err != nil {
		return nil, err
	}
	return p.runWithConfiguredBackend(ctx, data, opts)
}

func (p *App) runWithConfiguredBackend(ctx context.Context, yamlBytes []byte, opts RunOptions) (*pipeline.RunResult, error) {
	events, unsub := p.events.Subscribe()
	defer unsub()

	projectID := opts.ProjectID
	if projectID == "" {
		projectID = project.DefaultID
	}
	// An embedder's Run is execution-plane API: it creates the execution
	// row it needs and writes no directory entry.
	if err := p.CreateProject(ctx, projectID); err != nil {
		return nil, fmt.Errorf("run: create project: %w", err)
	}
	projectCtx := project.WithContext(ctx, project.Context{ID: projectID})
	runID, err := p.runs.StartRunFromAPI(projectCtx, runlifecycle.RunRequest{YAML: string(yamlBytes), Params: opts.Params, Vars: opts.Vars})
	if err != nil {
		return nil, err
	}
	if _, err := waitForRunCompleted(ctx, events, runID); err != nil {
		return nil, fmt.Errorf("run: wait for completion: %w", err)
	}
	return p.buildRunResult(ctx, projectID, runID)
}

// waitForRunCompleted waits for run.completed event with the given run ID and returns its status.
func waitForRunCompleted(ctx context.Context, events <-chan event.Event, runID string) (string, error) {
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case e, ok := <-events:
			if !ok {
				return "", fmt.Errorf("event channel closed")
			}
			if e.Type != "run.completed" {
				continue
			}
			if id, _ := e.Fields["run_id"].(string); id != runID {
				continue
			}
			status, _ := e.Fields["status"].(string)
			return status, nil
		}
	}
}

// buildRunResult reads the run and step records from the DB and constructs a RunResult.
func (p *App) buildRunResult(ctx context.Context, projectID, runID string) (*pipeline.RunResult, error) {
	r, err := p.repos.Run.Get(ctx, projectID, runID)
	if err != nil {
		return nil, fmt.Errorf("get run: %w", err)
	}
	steps, err := p.repos.Step.List(ctx, projectID, runID)
	if err != nil {
		return nil, fmt.Errorf("list steps: %w", err)
	}

	result := &pipeline.RunResult{
		PipelineName: r.PipelineName,
		StartedAt:    r.StartedAt,
	}
	if r.EndedAt != nil {
		result.EndedAt = *r.EndedAt
	}
	result.Steps = make(map[string]*pipeline.StepResult, len(steps))
	for _, s := range steps {
		sr := &pipeline.StepResult{
			StepName: s.StepName,
			Status:   pipeline.StepStatus(s.Status),
			Attempts: s.Attempts,
			ErrMsg:   s.Error,
		}
		if s.StartedAt != nil {
			sr.StartedAt = *s.StartedAt
		}
		if s.EndedAt != nil {
			sr.EndedAt = *s.EndedAt
		}
		result.Steps[s.StepName] = sr
	}
	return result, nil
}

// Parse parses YAML only (for validation without execution)
func (p *App) Parse(yamlBytes []byte) (*pipeline.Pipeline, error) {
	return pipeline.Parse(yamlBytes)
}

// ParseFile parses a file only
func (p *App) ParseFile(path string) (*pipeline.Pipeline, error) {
	return pipeline.ParseFile(path)
}

// SetBackend registers an external execution environment such as a K8s Job launcher.
// When set, Dispatch is called immediately whenever a task becomes ready.
// Setting nil disables task dispatch until another backend is configured.
func (p *App) SetBackend(b pipelinedispatch.ExecutionBackend) {
	p.backend = b
	p.queue.SetBackend(b)
}

func (p *App) Config() Config {
	return p.cfg
}

// ResolveStorageURL derives the effective storage URL from the config.
// Priority: Storage.URL > file://{output_dir}/store.
func (cfg Config) ResolveStorageURL() string { return resolveStorageURL(cfg) }

// injectStorageCredential resolves a system-scoped credential and injects its
// access key material into an s3:// storage URL's query string; the
// credential must be of kind s3. Other schemes are returned unchanged. Values
// already present in the URL are not overwritten.
func injectStorageCredential(ctx context.Context, store *credential.Store, storageURL, credentialRef string) (string, error) {
	if store == nil {
		return "", fmt.Errorf("credential store unavailable")
	}
	u, err := url.Parse(storageURL)
	if err != nil {
		return "", fmt.Errorf("parse storage url: %w", err)
	}

	q := u.Query()
	setIfAbsent := func(key, value string) {
		if value != "" && q.Get(key) == "" {
			q.Set(key, value)
		}
	}

	switch u.Scheme {
	case "s3":
		val, err := store.ResolveS3(ctx, project.SystemID, credentialRef)
		if err != nil {
			return "", err
		}
		setIfAbsent("accessKey", val.Data["access_key_id"])
		setIfAbsent("secretKey", val.Data["secret_access_key"])
		setIfAbsent("sessionToken", val.Data["session_token"])
	default:
		slog.Warn("storage.credentialRef ignored: scheme does not support credential injection", "scheme", u.Scheme)
		return storageURL, nil
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// redactStorageURL masks credential query params (and any userinfo password)
// a storage URL may carry, so it's safe to include in log output.
func redactStorageURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "<redacted: unparseable storage url>"
	}
	if u.User != nil {
		if _, hasPassword := u.User.Password(); hasPassword {
			u.User = url.UserPassword(u.User.Username(), "***")
		}
	}
	q := u.Query()
	for _, key := range []string{"accessKey", "secretKey", "sessionToken"} {
		if q.Get(key) != "" {
			q.Set(key, "***")
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// resolveStorageURL is the internal implementation.
// Priority: Storage.URL > file://{output_dir}/store (built-in).
func resolveStorageURL(cfg Config) string {
	if cfg.Storage.URL != "" {
		return cfg.Storage.URL
	}
	// Default: built-in file server under output directory.
	outputDir := cfg.OutputDir
	if outputDir == "" {
		outputDir = "./piper-outputs"
	}
	return "file://" + filepath.Join(outputDir, "store")
}
