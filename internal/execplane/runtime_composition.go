package execplane

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/gin-gonic/gin"

	corev1 "k8s.io/api/core/v1"

	"github.com/loykin/piper/internal/access"
	"github.com/loykin/piper/internal/artifact"
	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/event"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/dispatch/localdriver"
	notebookk8sdriver "github.com/loykin/piper/internal/notebook/dispatch/localdriver/k8s"
	"github.com/loykin/piper/internal/notebook/notebookdriver"
	notebookdocker "github.com/loykin/piper/internal/notebook/notebookdriver/docker"
	notebookprocess "github.com/loykin/piper/internal/notebook/notebookdriver/process"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipelinedispatch"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/queue"
	"github.com/loykin/piper/internal/serving"
	servinglocaldriver "github.com/loykin/piper/internal/serving/dispatch/localdriver"
	servingk8sdriver "github.com/loykin/piper/internal/serving/dispatch/localdriver/k8s"
	"github.com/loykin/piper/internal/serving/servingdriver"
	servingdocker "github.com/loykin/piper/internal/serving/servingdriver/docker"
	servingprocess "github.com/loykin/piper/internal/serving/servingdriver/process"
	"github.com/loykin/piper/internal/statsstore"
	"github.com/loykin/piper/internal/storage"
	"github.com/loykin/piper/internal/store/execstore"
)

// runtimeObserver is implemented by runtimes that reconcile infrastructure
// state asynchronously. Runtime selection belongs in this composition file;
// domain managers only depend on their driver contracts.
type runtimeObserver interface {
	Observe(context.Context)
}

// Runtime defaults. The composition root owns them: a library embedder and
// the CLI get the same values.
const (
	// defaultK8sJobTTLAfterFinishedSeconds applies when
	// runtime.k8s.ttl_after_finished is unset, so completed pipeline Jobs
	// don't accumulate in the cluster forever (24h).
	defaultK8sJobTTLAfterFinishedSeconds int32 = 24 * 60 * 60
	// defaultPipelineRunnerImage is the image whose piper binary k8s Jobs
	// and the serving artifact fetcher run.
	defaultPipelineRunnerImage = "ghcr.io/loykin/piper:latest"
	defaultK8sImagePullPolicy  = "IfNotPresent"
	// defaultHostConcurrency bounds concurrent docker/baremetal steps on
	// the Piper host.
	defaultHostConcurrency = 4
)

// withDefaults fills the unset runtime settings. Unset (nil) TTL means "not
// configured", not "keep Jobs forever": an operator who wants no TTL sets
// ttl_after_finished: 0, which the k8s launcher respects as-is.
func (c RuntimeConfig) withDefaults() RuntimeConfig {
	if c.K8s.TTLAfterFinished == nil {
		ttl := defaultK8sJobTTLAfterFinishedSeconds
		c.K8s.TTLAfterFinished = &ttl
	}
	if c.K8s.PipelineRunnerImage == "" {
		c.K8s.PipelineRunnerImage = defaultPipelineRunnerImage
	}
	if c.K8s.ImagePullPolicy == "" {
		c.K8s.ImagePullPolicy = defaultK8sImagePullPolicy
	}
	if c.Docker.Concurrency == 0 {
		c.Docker.Concurrency = defaultHostConcurrency
	}
	if c.Baremetal.Concurrency == 0 {
		c.Baremetal.Concurrency = defaultHostConcurrency
	}
	return c
}

// composeRuntimeSettings is what the UI is told about the runtime: its name
// and, for k8s, the namespaces workloads may use.
func composeRuntimeSettings(cfg Config) RuntimeSettings {
	settings := RuntimeSettings{Type: cfg.Runtime.Type}
	if cfg.Runtime.Type == RuntimeK8s {
		settings.Namespaces = cfg.Runtime.K8s.Namespaces
	}
	return settings
}

// workloadAccess is how this installation's workloads reach the artifact
// store (internal/access): one step strategy, one model strategy, and the
// /store routes, chosen here once for the runtime.
type workloadAccess struct {
	planStep      func(ctx context.Context, projectID string) (access.StepPlan, error)
	planModel     func(ctx context.Context, projectID string, m artifact.Model) (serving.ModelPlan, error)
	registerStore func(gin.IRoutes)
}

// composeAccess picks the access strategies. Baremetal steps and services
// use the server's own store on the host, so it mounts no /store; docker
// steps reach the store through /store but its services read a host folder;
// k8s steps and services both go through /store.
func composeAccess(cfg Config, store storage.Store, storeURL string, projects project.ExecutionRepository) (workloadAccess, error) {
	tokens := &access.Tokens{Key: []byte(cfg.Server.WorkloadKey), Projects: projects}
	mountStore := func(r gin.IRoutes) { tokens.RegisterStore(r, store) }
	storeSteps := access.StoreSteps{WorkloadURL: cfg.Runtime.WorkloadURL, Tokens: tokens}
	hostModels := access.HostModels{Store: store, CacheRoot: objectkey.CacheRoot(cfg.OutputDir)}
	switch cfg.Runtime.Type {
	case RuntimeBaremetal:
		slog.Warn("baremetal runtime: workloads run as the server's OS user; projects are not isolated from each other (ADR 0007)")
		steps := access.DirectSteps{StoreURL: storeURL, StoreToken: cfg.Storage.Token, WorkRoot: objectkey.WorkRoot(cfg.OutputDir)}
		return workloadAccess{planStep: steps.Step, planModel: hostModels.Model, registerStore: func(gin.IRoutes) {}}, nil
	case RuntimeDocker:
		return workloadAccess{planStep: storeSteps.Step, planModel: hostModels.Model, registerStore: mountStore}, nil
	case RuntimeK8s:
		models := access.FetchModels{WorkloadURL: cfg.Runtime.WorkloadURL, Tokens: tokens}
		return workloadAccess{planStep: storeSteps.Step, planModel: models.Model, registerStore: mountStore}, nil
	default:
		return workloadAccess{}, fmt.Errorf("runtime.type must be k8s, docker, or baremetal")
	}
}

type servingRuntime struct {
	manager  *serving.Manager
	observer runtimeObserver
}

// servingProcessDir is where the baremetal serving driver keeps its PID, meta
// and log files: under this installation's data dir, so another installation
// on the same host (or another test run) never sees or adopts its services.
func servingProcessDir(outputDir string) string {
	return filepath.Join(outputDir, "serving-processes")
}

// pipelineMetaDir is the same for the baremetal pipeline driver:
// runtime.baremetal.meta_dir, or a directory under this installation's own.
func pipelineMetaDir(cfg Config) string {
	if cfg.Runtime.Baremetal.MetaDir != "" {
		return cfg.Runtime.Baremetal.MetaDir
	}
	return filepath.Join(cfg.OutputDir, "pipeline-meta")
}

func composeServingRuntime(cfg Config, repos *execstore.Repos, stats *statsstore.Store, credentials *credential.Store) (servingRuntime, error) {
	var result servingRuntime
	var driver serving.Driver
	statusSink := serving.NewStatusSink(repos.Serving)

	// The docker and baremetal serving drivers share the local driver
	// (service slots, health checks, recovery) and differ only in the
	// backend that runs the service.
	local := func(backend servingdriver.Driver) (serving.Driver, error) {
		d, err := servinglocaldriver.New(servinglocaldriver.Config{
			RuntimeID:   servingLocalRuntimeID,
			Driver:      backend,
			LogClient:   localLogPushClient{stats: stats},
			EnvResolver: credentials.ResolveEnv,
			ReportStatus: func(projectID, name, status, reason, endpoint string) error {
				return statusSink.Update(context.Background(), projectID, servingLocalRuntimeID, name, status, reason, endpoint)
			},
		})
		if err != nil {
			return nil, fmt.Errorf("create serving local driver: %w", err)
		}
		// Same as the notebook local driver: reattach or report what changed
		// while the server was down.
		if err := d.Recover(context.Background()); err != nil {
			return nil, fmt.Errorf("recover serving local driver: %w", err)
		}
		return d, nil
	}

	switch cfg.Runtime.Type {
	case RuntimeDocker:
		backend, err := servingdocker.New(servingdocker.Config{RuntimeID: servingLocalRuntimeID, Network: cfg.Runtime.Docker.Network})
		if err != nil {
			return result, fmt.Errorf("create serving docker driver: %w", err)
		}
		if driver, err = local(backend); err != nil {
			return result, err
		}
	case RuntimeBaremetal:
		backend, err := servingprocess.New(servingprocess.Config{Dir: servingProcessDir(cfg.OutputDir)})
		if err != nil {
			return result, fmt.Errorf("create serving process driver: %w", err)
		}
		if driver, err = local(backend); err != nil {
			return result, err
		}
	case RuntimeK8s:
		k8s, err := servingk8sdriver.New(servingk8sdriver.Config{
			RuntimeID:            servingK8sLocalRuntimeID,
			Namespaces:           cfg.Runtime.K8s.Namespaces,
			Client:               cfg.Runtime.K8s.Client,
			ArtifactFetcherImage: cfg.Runtime.K8s.PipelineRunnerImage,
			ArtifactPullPolicy:   corev1.PullPolicy(cfg.Runtime.K8s.ImagePullPolicy),
			LogClient:            localLogPushClient{stats: stats},
			ReportStatus: func(projectID, name, status, reason, endpoint string) error {
				return statusSink.Update(context.Background(), projectID, servingK8sLocalRuntimeID, name, status, reason, endpoint)
			},
		})
		if err != nil {
			return result, fmt.Errorf("create serving k8s driver: %w", err)
		}
		driver = k8s
		result.observer = k8s
	default:
		return result, fmt.Errorf("runtime.type must be k8s, docker, or baremetal")
	}

	result.manager = serving.NewWithStatusSink(repos.Serving, driver, statusSink)
	return result, nil
}

type notebookRuntime struct {
	manager   *notebook.Manager
	workspace notebook.WorkspaceReader
	observer  runtimeObserver
}

func composeNotebookRuntime(cfg Config, repos *execstore.Repos, stats *statsstore.Store, credentials *credential.Store) (notebookRuntime, error) {
	var result notebookRuntime
	var driver notebook.Driver
	var err error
	statusSink := notebook.NewStatusSink(repos.Notebook, repos.NotebookVolume)

	// The docker and baremetal notebook drivers share the local driver
	// (ports, volumes under notebooks_root, recovery) and differ only in the
	// backend that runs the server.
	local := func(backend notebookdriver.Driver) (notebook.Driver, error) {
		d, err := localdriver.New(localdriver.Config{
			RuntimeID:     notebookLocalRuntimeID,
			Driver:        backend,
			NotebooksRoot: cfg.Notebook.NotebooksRoot,
			PortRange:     cfg.Notebook.PortRange,
			LogClient:     localLogPushClient{stats: stats},
			EnvResolver:   credentials.ResolveEnv,
			ReportStatus: func(projectID, name string, r notebook.StatusReport) error {
				return statusSink.Update(context.Background(), projectID, notebookLocalRuntimeID, name, r)
			},
		})
		if err != nil {
			return nil, fmt.Errorf("create notebook local driver: %w", err)
		}
		// Reattach to notebooks that outlived the previous server process and
		// report the ones that died meanwhile; k8s gets the same from Observe.
		if err := d.Recover(context.Background()); err != nil {
			return nil, fmt.Errorf("recover notebook local driver: %w", err)
		}
		return d, nil
	}

	switch cfg.Runtime.Type {
	case RuntimeDocker:
		backend, err := notebookdocker.New(notebookdocker.Config{Network: cfg.Runtime.Docker.Network}, notebookLocalRuntimeID)
		if err != nil {
			return result, fmt.Errorf("create notebook docker driver: %w", err)
		}
		if driver, err = local(backend); err != nil {
			return result, err
		}
		result.workspace = notebook.LocalWorkspaceReader{}
	case RuntimeBaremetal:
		if driver, err = local(notebookprocess.New(cfg.Notebook.NotebooksRoot)); err != nil {
			return result, err
		}
		result.workspace = notebook.LocalWorkspaceReader{}
	case RuntimeK8s:
		result.workspace = &notebookk8sdriver.WorkspaceReader{
			Client: cfg.Runtime.K8s.Client, RestConfig: cfg.Runtime.K8s.RestConfig, Namespaces: cfg.Runtime.K8s.Namespaces,
		}
		k8s, err := notebookk8sdriver.New(notebookk8sdriver.Config{
			RuntimeID: notebookK8sLocalRuntimeID, Namespaces: cfg.Runtime.K8s.Namespaces,
			Client: cfg.Runtime.K8s.Client, LogClient: localLogPushClient{stats: stats},
			ReportStatus: func(projectID, name string, r notebook.StatusReport) error {
				return statusSink.Update(context.Background(), projectID, notebookK8sLocalRuntimeID, name, r)
			},
		})
		if err != nil {
			return result, fmt.Errorf("create notebook k8s driver: %w", err)
		}
		driver = k8s
		result.observer = k8s
	default:
		return result, fmt.Errorf("runtime.type must be k8s, docker, or baremetal")
	}

	result.manager = notebook.NewWithStatusSink(repos.Notebook, repos.NotebookVolume, driver, statusSink)
	return result, nil
}

// pipelineRuntime is the composed pipeline runtime: the queue's backend,
// its pipeline gate, and the observer that recovers and reconciles its work.
type pipelineRuntime struct {
	backend   queue.ExecutionBackend
	validator pipeline.RuntimeValidator
	observer  runtimeObserver
}

func composePipelineRuntime(cfg Config, ctx context.Context, planStep func(context.Context, string) (access.StepPlan, error), stats *statsstore.Store, q *queue.Queue, publisher event.Publisher) (pipelineRuntime, error) {
	complete := func(result proto.TaskResult) error {
		applied, err := q.CompleteApplied(context.Background(), result)
		if applied {
			// Only persist metrics/publish metric.recorded for a report that
			// actually transitioned the step — a duplicate report for an
			// already-terminal step (e.g. k8s Job recovery re-observing a
			// Job that finished before the last server restart, see
			// k8slauncher.RecoverJobs) must not re-insert metrics or
			// re-trigger metric-based Alert Rule notifications.
			persistTaskMetrics(context.Background(), stats, publisher, result)
		}
		return err
	}
	logClient := localLogPushClient{stats: stats, events: publisher}

	switch cfg.Runtime.Type {
	case RuntimeK8s:
		backend, err := pipelinedispatch.NewK8sBackend(pipelinedispatch.K8sBackendConfig{
			Context: ctx, Client: cfg.Runtime.K8s.Client, Namespaces: cfg.Runtime.K8s.Namespaces,
			PipelineRunnerImage: cfg.Runtime.K8s.PipelineRunnerImage, ImagePullPolicy: cfg.Runtime.K8s.ImagePullPolicy,
			TTLAfterFinished: cfg.Runtime.K8s.TTLAfterFinished, PlanStep: planStep,
			LogClient: logClient, Complete: complete, RenewLeases: q.RenewLeases,
			KnownTask: q.IsTrackingTask,
		})
		return pipelineRuntime{backend: backend, validator: backend, observer: backend}, err
	case RuntimeDocker:
		backend, err := pipelinedispatch.NewDockerBackend(pipelinedispatch.DockerBackendConfig{
			Network: cfg.Runtime.Docker.Network, Concurrency: cfg.Runtime.Docker.Concurrency, PlanStep: planStep,
			LogClient: logClient, Complete: complete, RenewLeases: q.RenewLeases,
		})
		return pipelineRuntime{backend: backend, validator: backend, observer: backend}, err
	case RuntimeBaremetal:
		backend, err := pipelinedispatch.NewBaremetalBackend(pipelinedispatch.BaremetalBackendConfig{
			MetaDir: pipelineMetaDir(cfg), Concurrency: cfg.Runtime.Baremetal.Concurrency, PlanStep: planStep,
			LogClient: logClient, Complete: complete, RenewLeases: q.RenewLeases,
		})
		return pipelineRuntime{backend: backend, validator: backend, observer: backend}, err
	default:
		return pipelineRuntime{}, fmt.Errorf("runtime.type must be k8s, docker, or baremetal")
	}
}
