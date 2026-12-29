package execplane

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/gin-gonic/gin"

	corev1 "k8s.io/api/core/v1"

	"github.com/loykin/piper/internal/access"
	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/docker"
	"github.com/loykin/piper/internal/event"
	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/folderserver/host"
	folderdocker "github.com/loykin/piper/internal/folderserver/host/docker"
	folderprocess "github.com/loykin/piper/internal/folderserver/host/process"
	folderk8s "github.com/loykin/piper/internal/folderserver/k8s"
	"github.com/loykin/piper/internal/hostserver"
	hostdocker "github.com/loykin/piper/internal/hostserver/docker"
	hostprocess "github.com/loykin/piper/internal/hostserver/process"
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
	"github.com/loykin/piper/internal/statsstore"
	"github.com/loykin/piper/internal/storage"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/workloadlog"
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
	defaultK8sImagePullPolicy                  = "IfNotPresent"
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
		c.K8s.PipelineRunnerImage = defaultPipelineRunnerImage()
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
// store (internal/access): one step strategy, one folder strategy, and the
// /store routes, chosen here once for the runtime.
type workloadAccess struct {
	prepareStep   func(ctx context.Context, task *proto.Task) (access.StepPlan, error)
	planFolder    func(ctx context.Context, projectID, key string) (folderserver.Folder, error)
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
	hostFolders := access.HostFolders{Store: store, CacheRoot: objectkey.CacheRoot(cfg.OutputDir)}
	switch cfg.Runtime.Type {
	case RuntimeBaremetal:
		slog.Warn("baremetal runtime: workloads run as the server's OS user; projects are not isolated from each other (ADR 0007)")
		steps := access.DirectSteps{StoreURL: storeURL, StoreToken: cfg.Storage.Token, WorkRoot: objectkey.WorkRoot(cfg.OutputDir)}
		return workloadAccess{prepareStep: access.PrepareStep(store, steps.Step), planFolder: hostFolders.Folder, registerStore: func(gin.IRoutes) {}}, nil
	case RuntimeDocker:
		return workloadAccess{prepareStep: access.PrepareStep(store, storeSteps.Step), planFolder: hostFolders.Folder, registerStore: mountStore}, nil
	case RuntimeK8s:
		folders := access.FetchFolders{WorkloadURL: cfg.Runtime.WorkloadURL, Tokens: tokens}
		return workloadAccess{prepareStep: access.PrepareStep(store, storeSteps.Step), planFolder: folders.Folder, registerStore: mountStore}, nil
	default:
		return workloadAccess{}, fmt.Errorf("runtime.type must be k8s, docker, or baremetal")
	}
}

type servingRuntime struct {
	manager  *serving.Manager
	observer runtimeObserver
}

// servingProcessDir is where the baremetal runtime keeps its services' PID, meta
// and log files: under this installation's data dir, so another installation
// on the same host (or another test run) never sees or adopts its services.
func servingProcessDir(outputDir string) string {
	return filepath.Join(outputDir, "serving-processes")
}

// notebooksRoot is the absolute directory of the notebook volumes on this host. The
// baremetal notebook driver keeps the files of its processes under it.
func notebooksRoot(cfg Config) (string, error) {
	root := cfg.Notebook.NotebooksRoot
	if root == "" {
		root = "notebooks"
	}
	return filepath.Abs(root)
}

// pipelineMetaDir is servingProcessDir for the baremetal pipeline driver:
// runtime.baremetal.meta_dir, or a directory under this installation's own.
func pipelineMetaDir(cfg Config) string {
	if cfg.Runtime.Baremetal.MetaDir != "" {
		return cfg.Runtime.Baremetal.MetaDir
	}
	return filepath.Join(cfg.OutputDir, "pipeline-meta")
}

// servingPortRange is where a service without run.port gets one. It is below the ports
// the operating system gives to outgoing connections, which could take it while
// the model loads.
const servingPortRange = "20000-29999"

func composeServingRuntime(cfg Config, repos *execstore.Repos, credentials *credential.Store) (servingRuntime, error) {
	var result servingRuntime
	var driver folderserver.Driver
	statusSink := serving.NewStatusSink(repos.Serving)

	// Docker and baremetal share the local driver and the life of a server
	// (hostserver); they differ in the engine and in how a service starts on it.
	local := func(engine hostserver.Engine, backend host.Backend) (folderserver.Driver, error) {
		d := host.New(host.Config{
			Engine:      engine,
			Backend:     backend,
			PortRange:   servingPortRange,
			EnvResolver: credentials.ResolveEnv,
			ReportStatus: func(projectID, name, status, reason string) error {
				return statusSink.Update(context.Background(), projectID, name, status, reason, "")
			},
		})
		// Same as the notebook local driver: reattach or report what changed
		// while the server was down.
		if err := d.Recover(context.Background()); err != nil {
			return nil, fmt.Errorf("recover serving local driver: %w", err)
		}
		return d, nil
	}

	switch cfg.Runtime.Type {
	case RuntimeDocker:
		client, err := docker.NewClient()
		if err != nil {
			return result, fmt.Errorf("create serving docker client: %w", err)
		}
		engine := hostdocker.New(client, "serving")
		if driver, err = local(engine, folderdocker.New(folderdocker.Config{Network: cfg.Runtime.Docker.Network}, engine)); err != nil {
			return result, err
		}
	case RuntimeBaremetal:
		engine := hostprocess.New(servingProcessDir(cfg.OutputDir))
		var err error
		if driver, err = local(engine, folderprocess.New(engine)); err != nil {
			return result, err
		}
	case RuntimeK8s:
		k8s, err := folderk8s.New(folderk8s.Config{
			Kind:                 "serving",
			ObjectName:           func(projectID, name string) string { return projectID + "--" + name },
			SecretPrefix:         "piper-svc-",
			Namespaces:           cfg.Runtime.K8s.Namespaces,
			Client:               cfg.Runtime.K8s.Client,
			ArtifactFetcherImage: cfg.Runtime.K8s.PipelineRunnerImage,
			ArtifactPullPolicy:   corev1.PullPolicy(cfg.Runtime.K8s.ImagePullPolicy),
			EnvResolver:          credentials.ResolveEnv,
			ReportStatus: func(projectID, name, status, reason, endpoint string) error {
				return statusSink.Update(context.Background(), projectID, name, status, reason, endpoint)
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

func composeNotebookRuntime(cfg Config, repos *execstore.Repos, credentials *credential.Store) (notebookRuntime, error) {
	var result notebookRuntime
	var driver notebook.Driver
	statusSink := notebook.NewStatusSink(repos.Notebook)

	root, err := notebooksRoot(cfg)
	if err != nil {
		return result, err
	}
	// As for services, docker and baremetal share all but the engine and the
	// start of a server.
	local := func(engine hostserver.Engine, backend notebookdriver.Driver) (notebook.Driver, error) {
		d := localdriver.New(localdriver.Config{
			Engine:        engine,
			Driver:        backend,
			NotebooksRoot: root,
			PortRange:     cfg.Notebook.PortRange,
			EnvResolver:   credentials.ResolveEnv,
			ReportStatus: func(projectID, name string, r notebook.StatusReport) error {
				return statusSink.Update(context.Background(), projectID, name, r)
			},
		})
		// Reattach to notebooks that outlived the previous server process and
		// report the ones that died meanwhile; k8s gets the same from Observe.
		if err := d.Recover(context.Background()); err != nil {
			return nil, fmt.Errorf("recover notebook local driver: %w", err)
		}
		return d, nil
	}

	switch cfg.Runtime.Type {
	case RuntimeDocker:
		client, err := docker.NewClient()
		if err != nil {
			return result, fmt.Errorf("create notebook docker client: %w", err)
		}
		engine := hostdocker.New(client, "notebook")
		backend, err := notebookdocker.New(notebookdocker.Config{Network: cfg.Runtime.Docker.Network}, engine)
		if err != nil {
			return result, fmt.Errorf("create notebook docker driver: %w", err)
		}
		if driver, err = local(engine, backend); err != nil {
			return result, err
		}
		result.workspace = notebook.LocalWorkspaceReader{}
	case RuntimeBaremetal:
		engine := hostprocess.New(filepath.Join(root, ".piper", "processes"))
		if driver, err = local(engine, notebookprocess.New(engine)); err != nil {
			return result, err
		}
		result.workspace = notebook.LocalWorkspaceReader{}
	case RuntimeK8s:
		result.workspace = &notebookk8sdriver.WorkspaceReader{
			Client: cfg.Runtime.K8s.Client, RestConfig: cfg.Runtime.K8s.RestConfig, Namespaces: cfg.Runtime.K8s.Namespaces,
			ReaderImage: cfg.Runtime.K8s.PipelineRunnerImage, ImagePullPolicy: cfg.Runtime.K8s.ImagePullPolicy,
		}
		k8s, err := notebookk8sdriver.New(notebookk8sdriver.Config{
			Namespaces:  cfg.Runtime.K8s.Namespaces,
			Client:      cfg.Runtime.K8s.Client,
			EnvResolver: credentials.ResolveEnv,
			ReportStatus: func(projectID, name string, r notebook.StatusReport) error {
				return statusSink.Update(context.Background(), projectID, name, r)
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

// stepLogReader reads the log a pipeline runtime keeps of a step's attempt, as
// workloadlog.Read does.
type stepLogReader interface {
	Logs(ctx context.Context, step proto.StepAttempt, cursor string, follow bool, emit func(workloadlog.Line) error) error
}

// pipelineRuntime is the composed pipeline runtime: the queue's backend,
// the reader of its steps' logs, its pipeline gate, and, for a runtime that needs one, its reconcile loop.
type pipelineRuntime struct {
	backend   queue.ExecutionBackend
	logs      stepLogReader
	validator pipeline.RuntimeValidator
	observer  runtimeObserver
}

func composePipelineRuntime(cfg Config, prepareStep func(context.Context, *proto.Task) (access.StepPlan, error), store storage.Store, stats *statsstore.Store, q *queue.Queue, publisher event.Publisher) (pipelineRuntime, error) {
	complete := func(result proto.TaskResult) error {
		applied, err := q.CompleteApplied(context.Background(), result)
		if applied {
			// Only persist metrics/publish metric.recorded for a report that
			// actually transitioned the step — a duplicate report for an
			// already-terminal step must not re-insert metrics or
			// re-trigger metric-based Alert Rule notifications.
			persistTaskMetrics(context.Background(), stats, publisher, result)
			persistLogMetrics(context.Background(), store, stats, publisher, result)
		}
		return err
	}

	switch cfg.Runtime.Type {
	case RuntimeK8s:
		backend, err := pipelinedispatch.NewK8sBackend(pipelinedispatch.K8sBackendConfig{
			Client: cfg.Runtime.K8s.Client, Namespaces: cfg.Runtime.K8s.Namespaces,
			PipelineRunnerImage: cfg.Runtime.K8s.PipelineRunnerImage, ImagePullPolicy: cfg.Runtime.K8s.ImagePullPolicy,
			TTLAfterFinished: cfg.Runtime.K8s.TTLAfterFinished, PrepareStep: prepareStep,
			Complete: complete,
		})
		return pipelineRuntime{backend: backend, logs: backend, validator: backend, observer: backend}, err
	case RuntimeDocker:
		backend, err := pipelinedispatch.NewDockerBackend(pipelinedispatch.DockerBackendConfig{
			Network: cfg.Runtime.Docker.Network, Concurrency: cfg.Runtime.Docker.Concurrency, PrepareStep: prepareStep,
			Complete: complete,
		})
		return pipelineRuntime{backend: backend, logs: backend, validator: backend}, err
	case RuntimeBaremetal:
		backend, err := pipelinedispatch.NewBaremetalBackend(pipelinedispatch.BaremetalBackendConfig{
			MetaDir: pipelineMetaDir(cfg), WorkRoot: objectkey.WorkRoot(cfg.OutputDir), Concurrency: cfg.Runtime.Baremetal.Concurrency, PrepareStep: prepareStep,
			Complete: complete,
		})
		return pipelineRuntime{backend: backend, logs: backend, validator: backend}, err
	default:
		return pipelineRuntime{}, fmt.Errorf("runtime.type must be k8s, docker, or baremetal")
	}
}
