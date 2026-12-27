// Package localdriver implements serving.Driver directly in-process for
// docker and baremetal (process) runtimes — no remote runtime/tunnel
// involved, mirroring the Pipeline (docs/architecture/execution-model.md) and the Notebook domain's
// direct-runtime treatment (internal/notebook/dispatch/localdriver).
//
// K8s is implemented by the sibling localdriver/k8s package at the higher
// serving.Driver boundary because Deployment/Service lifecycle does not fit
// the docker/process driver's process-like contract.
package localdriver

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/loykin/piper/internal/manifest"
	iprocess "github.com/loykin/piper/internal/process"
	"github.com/loykin/piper/internal/redact"
	"github.com/loykin/piper/internal/serving"
	servingdriver "github.com/loykin/piper/internal/serving/servingdriver"
	"github.com/loykin/piper/internal/workloadlog"
)

// EnvResolver resolves manifest.EnvVar entries (including credentialRef)
// into "KEY=value" strings. Mirrors internal/serving/dispatch.EnvResolver,
// redefined locally so this package has no dependency on the remote-dispatch
// package.
type EnvResolver func(ctx context.Context, projectID string, env []manifest.EnvVar) ([]string, error)

// Config configures a direct, in-process serving driver.
type Config struct {
	// Driver is the backend that runs services on this host
	// (servingdriver/docker or servingdriver/process), picked by the
	// composition root. Required.
	Driver servingdriver.Driver
	// EnvResolver expands credentialRef entries in spec.Options.Env. Optional.
	EnvResolver EnvResolver
	// HealthCheckTimeout bounds how long Deploy's background goroutine waits
	// for the service to answer its health path before reporting it failed.
	// Zero means 10 minutes, the K8s driver's limit.
	HealthCheckTimeout time.Duration
	// ReportStatus delivers an async status update once a backgrounded
	// health check actually completes or fails, called in-process instead of
	// over a tunnel. Required.
	ReportStatus func(projectID, name, status, reason, endpoint string) error
}

type activeService struct {
	projectID, name string
	gen             uint64 // distinguishes stale OnExit callbacks from a superseded deploy
	exitAs          string // overrides the exit status OnExit reports (see failDeploy, Stop)
	exitReason      string // reason reported with exitAs (see failDeploy)
	interrupt       context.CancelFunc
	started         chan struct{} // closed when the backend's Deploy has returned
}

// Driver implements serving.Driver directly against a local
// servingdriver.Driver (docker or process). Call Recover once at startup to
// reattach to services that survived a restart.
type Driver struct {
	cfg    Config
	driver servingdriver.Driver

	mu       sync.Mutex
	services map[string]*activeService // "projectID:name" -> active
	nextGen  uint64
}

// New constructs a Driver. cfg.ReportStatus is required.
func New(cfg Config) (*Driver, error) {
	if cfg.ReportStatus == nil {
		return nil, fmt.Errorf("localdriver: ReportStatus is required")
	}
	if cfg.Driver == nil {
		return nil, fmt.Errorf("localdriver: Driver is required")
	}
	return &Driver{
		cfg:      cfg,
		driver:   cfg.Driver,
		services: make(map[string]*activeService),
	}, nil
}

func serviceKey(projectID, name string) string { return projectID + ":" + name }

// runtimeName returns a name safe for process supervisors and Docker
// containers. Uses "__" separator since ":" is invalid in many runtime contexts.
func runtimeName(projectID, name string) string {
	if projectID == "" {
		return name
	}
	return projectID + "__" + name
}

// localEndpoint is where every backend serves a port: on this host only.
func localEndpoint(port int) string { return fmt.Sprintf("http://127.0.0.1:%d", port) }

// ValidateSpec implements serving.Driver with the backend's rules.
func (d *Driver) ValidateSpec(spec serving.ModelService) error {
	return d.driver.ValidateSpec(spec.Spec.Driver)
}

// Deploy registers the service and returns it as starting. Its own goroutine
// starts the runtime, image pull included, and reports running once the
// health check passes, or failed.
func (d *Driver) Deploy(ctx context.Context, spec serving.ModelService, model serving.ResolvedModel, yamlStr string) (*serving.Service, error) {
	projectID := spec.Metadata.ProjectID
	name := spec.Metadata.Name
	rt := spec.Spec.Run
	if len(rt.Command) == 0 {
		return nil, fmt.Errorf("localdriver: run.command must not be empty")
	}
	if rt.Port == 0 {
		return nil, fmt.Errorf("localdriver: run.port must be set")
	}

	// The composed model planner (access.HostModels) gives docker and
	// baremetal a host folder: under the store root for the built-in store,
	// or a staged copy under the cache root. This driver never downloads
	// anything.
	modelDir := model.HostDir

	var image string
	var dockerSpec *manifest.DriverDockerSpec
	if spec.Spec.Driver.Docker != nil {
		image = spec.Spec.Driver.Docker.Image
		dockerSpec = spec.Spec.Driver.Docker
	}
	var gpus string
	if spec.Spec.Driver.Process != nil {
		gpus = spec.Spec.Driver.Process.GPUs
	}

	// Merge: base system vars <- plain options.env <- pre-resolved secrets
	// (highest precedence). PIPER_MODEL_DIR is where the backend serves the
	// folder (docker: the read-only container mount; a process: the host
	// path).
	deployEnv := serving.WorkloadEnv(spec, d.driver.ModelDir(modelDir))
	for _, e := range spec.Spec.Options.Env {
		if e.ValueFrom == nil && e.Name != "" && e.Value != "" {
			deployEnv[e.Name] = e.Value
		}
	}
	resolvedEnv, err := d.resolveEnv(ctx, projectID, spec)
	if err != nil {
		return nil, err
	}
	for _, kv := range resolvedEnv {
		if idx := strings.IndexByte(kv, '='); idx > 0 {
			deployEnv[kv[:idx]] = kv[idx+1:]
		}
	}

	key := serviceKey(projectID, name)
	starting, interrupt := context.WithCancel(context.Background())
	started := make(chan struct{})
	d.mu.Lock()
	if _, exists := d.services[key]; exists {
		d.mu.Unlock()
		interrupt()
		return nil, fmt.Errorf("service %q is already active", name)
	}
	d.nextGen++
	gen := d.nextGen
	d.services[key] = &activeService{projectID: projectID, name: name, gen: gen, interrupt: interrupt, started: started}
	d.mu.Unlock()

	rn := runtimeName(projectID, name)
	secrets := redact.ValuesFromEnv(resolvedEnv)

	req := servingdriver.DeployRequest{
		ProjectID:   projectID,
		Name:        name,
		RuntimeName: rn,
		Image:       image,
		Docker:      dockerSpec,
		Command:     rt.Command,
		Env:         deployEnv,
		ModelDir:    modelDir,
		Port:        rt.Port,
		HealthPath:  rt.HealthPath,
		GPUs:        gpus,
		OnExit: func(status, lastLine string) {
			reason := ""
			if status == serving.StatusFailed {
				reason = exitReason(redact.Values(lastLine, secrets))
			}
			d.observed(key, gen, status, reason, "")
			interrupt()
		},
	}

	healthPath := rt.HealthPath
	if healthPath == "" {
		healthPath = "/"
	}
	healthTimeout := d.cfg.HealthCheckTimeout
	if healthTimeout <= 0 {
		healthTimeout = 10 * time.Minute
	}
	go func() {
		defer interrupt()
		endpoint, err := d.driver.Deploy(starting, req)
		close(started)
		if err != nil {
			slog.Error("localdriver: serving start failed", "name", name, "err", err)
			d.observed(key, gen, serving.StatusFailed, err.Error(), "")
			return
		}
		waiting, cancel := context.WithTimeout(starting, healthTimeout)
		defer cancel()
		if err := iprocess.WaitReady(waiting, endpoint+healthPath); err != nil {
			if starting.Err() != nil {
				return // stopped, or it exited: reported there
			}
			reason := fmt.Sprintf("health check %s did not succeed within %s", healthPath, healthTimeout)
			last := workloadlog.Last(func(emit func(workloadlog.Line) error) error {
				return d.driver.Logs(starting, rn, "", false, emit)
			})
			if last != "" {
				reason += "; last output: " + redact.Values(last, secrets)
			}
			if d.failDeploy(key, gen, reason) {
				slog.Warn("localdriver: serving health check timed out", "name", name, "endpoint", endpoint)
				if stopErr := d.driver.Stop(context.Background(), rn); stopErr != nil {
					slog.Warn("localdriver: serving stop after health failure failed", "name", name, "err", stopErr)
					d.report(projectID, name, serving.StatusFailed, reason, "")
				}
				// If Stop succeeds, the runtime's own OnExit callback fires
				// and reports "failed" via the exitAs override set by
				// failDeploy above.
			}
			return
		}
		d.observed(key, gen, serving.StatusRunning, "", endpoint)
	}()

	return &serving.Service{
		Name:      name,
		ProjectID: projectID,
		Artifact:  spec.Spec.Model.Label(),
		Status:    serving.StatusStarting,
		Endpoint:  localEndpoint(rt.Port),
		YAML:      yamlStr,
	}, nil
}

// resolveEnv returns the service's options.env as "KEY=value".
func (d *Driver) resolveEnv(ctx context.Context, projectID string, spec serving.ModelService) ([]string, error) {
	if d.cfg.EnvResolver == nil || len(spec.Spec.Options.Env) == 0 {
		return nil, nil
	}
	env, err := d.cfg.EnvResolver(ctx, projectID, spec.Spec.Options.Env)
	if err != nil {
		return nil, fmt.Errorf("serving env resolution: %w", err)
	}
	return env, nil
}

// Logs implements serving.Driver. It masks the values of the service's env.
func (d *Driver) Logs(ctx context.Context, svc *serving.Service, cursor string, follow bool, emit func(workloadlog.Line) error) error {
	secrets := func() ([]string, error) {
		// Not serving.Parse: a rule that is newer than the service must not
		// hide its log.
		var spec serving.ModelService
		if err := yaml.Unmarshal([]byte(svc.YAML), &spec); err != nil {
			return nil, fmt.Errorf("read the stored YAML: %w", err)
		}
		env, err := d.resolveEnv(ctx, svc.ProjectID, spec)
		return redact.ValuesFromEnv(env), err
	}
	return d.driver.Logs(ctx, runtimeName(svc.ProjectID, svc.Name), cursor, follow, workloadlog.Masked(emit, secrets))
}

// RemoveLog implements serving.Driver.
func (d *Driver) RemoveLog(_ context.Context, svc *serving.Service) error {
	return d.driver.RemoveLog(runtimeName(svc.ProjectID, svc.Name))
}

// Stop implements serving.Driver. It ends a start that is still under way
// first, so that nothing can come up after it. It releases the active slot
// before returning, so Manager can redeploy at once; a late OnExit of this
// generation is not current any more and says nothing about the replacement.
func (d *Driver) Stop(ctx context.Context, svc *serving.Service) error {
	key := serviceKey(svc.ProjectID, svc.Name)
	d.mu.Lock()
	active := d.services[key]
	if active != nil {
		if active.exitAs == "" {
			active.exitAs = serving.StatusStopped // however the runtime ends it
		}
		active.interrupt()
	}
	d.mu.Unlock()
	if active != nil {
		select {
		case <-active.started:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := d.driver.Stop(ctx, runtimeName(svc.ProjectID, svc.Name)); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.services[key] == active {
		delete(d.services, key)
	}
	return d.cfg.ReportStatus(svc.ProjectID, svc.Name, serving.StatusStopped, "", "")
}

// Recover reattaches to services that survived a process restart. Call once
// at startup (see the Recover contract in docs/playbooks/backend/runtime-drivers.md).
func (d *Driver) Recover(ctx context.Context) error {
	recoverable, ok := d.driver.(servingdriver.Recoverable)
	if !ok {
		return nil
	}
	onRecovered := func(rec servingdriver.RecoveredHandle) func(status string) {
		key := serviceKey(rec.ProjectID, rec.Name)
		endpoint := localEndpoint(rec.Port)
		started := make(chan struct{})
		close(started)
		d.mu.Lock()
		d.nextGen++
		gen := d.nextGen
		d.services[key] = &activeService{projectID: rec.ProjectID, name: rec.Name, gen: gen, interrupt: func() {}, started: started}
		d.mu.Unlock()
		d.report(rec.ProjectID, rec.Name, serving.StatusRunning, "", endpoint)

		return func(status string) {
			d.observed(key, gen, status, recoveredExitReason(status), "")
		}
	}
	onTerminal := func(rec servingdriver.RecoveredHandle, status string) {
		key := serviceKey(rec.ProjectID, rec.Name)
		d.mu.Lock()
		_, active := d.services[key]
		d.mu.Unlock()
		if !active {
			d.report(rec.ProjectID, rec.Name, status, recoveredExitReason(status), "")
		}
	}
	return recoverable.Recover(ctx, onRecovered, onTerminal)
}

// observed reports what the runtime did with deployment gen, unless that
// deployment is over. It holds mu, so nothing follows Stop's own report.
func (d *Driver) observed(key string, gen uint64, status, reason, endpoint string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	svc := d.services[key]
	if svc == nil || svc.gen != gen || (svc.exitAs != "" && status == serving.StatusRunning) {
		return
	}
	if status != serving.StatusRunning {
		if svc.exitAs != "" {
			status, reason = svc.exitAs, svc.exitReason
		}
		delete(d.services, key)
	}
	d.report(svc.projectID, svc.name, status, reason, endpoint)
}

// failDeploy marks the active service's next OnExit report as "failed"
// (instead of whatever the runtime's natural exit status would be) and
// confirms gen is still current.
func (d *Driver) failDeploy(key string, gen uint64, reason string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	svc := d.services[key]
	if svc == nil || svc.gen != gen || svc.exitAs != "" {
		return false
	}
	svc.exitAs = serving.StatusFailed
	svc.exitReason = reason
	return true
}

// exitReason explains a service that exited on its own, before or after it
// became healthy.
func exitReason(lastLine string) string {
	if lastLine == "" {
		return "exited without output"
	}
	return "exited; last output: " + lastLine
}

// recoveredExitReason explains a terminal status found for a service whose
// output was not captured by this server process (it ended while Piper was
// down, or before Piper reattached to it).
func recoveredExitReason(status string) string {
	if status == serving.StatusFailed {
		return "exited while the server was not attached; see the service's log"
	}
	return ""
}

func (d *Driver) report(projectID, name, status, reason, endpoint string) {
	if err := d.cfg.ReportStatus(projectID, name, status, reason, endpoint); err != nil {
		slog.Warn("localdriver: report status failed", "name", name, "status", status, "err", err)
	}
}

var _ serving.Driver = (*Driver)(nil)
