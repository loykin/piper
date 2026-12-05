// Package localdriver implements serving.Driver directly in-process for
// docker and baremetal (process) runtimes — no remote runtime/tunnel
// involved, mirroring the Pipeline (docs/architecture/execution-model.md) and the Notebook domain's
// direct-runtime treatment (pkg/notebook/dispatch/localdriver).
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

	"github.com/loykin/piper/internal/artifact"
	"github.com/loykin/piper/internal/logsink"
	iprocess "github.com/loykin/piper/internal/process"
	"github.com/loykin/piper/pkg/manifest"
	"github.com/loykin/piper/pkg/serving"
	servingdriver "github.com/loykin/piper/pkg/serving/servingdriver"
	servingdocker "github.com/loykin/piper/pkg/serving/servingdriver/docker"
	servingprocess "github.com/loykin/piper/pkg/serving/servingdriver/process"
)

// EnvResolver resolves manifest.EnvVar entries (including credentialRef)
// into "KEY=value" strings. Mirrors pkg/serving/dispatch.EnvResolver,
// redefined locally so this package has no dependency on the remote-dispatch
// package.
type EnvResolver func(ctx context.Context, projectID string, env []manifest.EnvVar) ([]string, error)

// Config configures a direct, in-process serving driver.
type Config struct {
	// RuntimeID is a fixed low-level identity used to populate Service.RuntimeID.
	// A real per-runtime ID is meaningless once dispatch is in-process (there
	// is only ever one owner), but the field stays populated so Manager's
	// existing ownership-check code (UpdateStatus comparing svc.RuntimeID)
	// keeps working unchanged.
	RuntimeID string
	// Infrastructure selects the underlying servingdriver.Driver: "docker" or "baremetal".
	Infrastructure string
	Docker         servingdocker.Config
	LogClient      logsink.PushClient
	// EnvResolver expands credentialRef entries in spec.Options.Env. Optional.
	EnvResolver EnvResolver
	// HealthCheckTimeout bounds how long Deploy's background goroutine waits
	// for the service to answer its health path before reporting it failed.
	// Zero means 30s.
	HealthCheckTimeout time.Duration
	// ReportStatus delivers an async status update once a backgrounded
	// health check actually completes or fails, called in-process instead of
	// over a tunnel. Required.
	ReportStatus func(projectID, name, status, reason, endpoint string) error
}

type activeService struct {
	projectID, name string
	gen             uint64 // distinguishes stale OnExit callbacks from a superseded deploy
	exitAs          string // overrides the exit status OnExit reports (see failDeploy)
	exitReason      string // reason reported with exitAs (see failDeploy)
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
	if cfg.RuntimeID == "" {
		return nil, fmt.Errorf("localdriver: RuntimeID is required")
	}
	if cfg.ReportStatus == nil {
		return nil, fmt.Errorf("localdriver: ReportStatus is required")
	}
	var drv servingdriver.Driver
	switch cfg.Infrastructure {
	case "docker":
		cfg.Docker.RuntimeID = cfg.RuntimeID
		d, err := servingdocker.New(cfg.Docker)
		if err != nil {
			return nil, fmt.Errorf("localdriver: docker driver: %w", err)
		}
		drv = d
	case "baremetal":
		drv = servingprocess.New(servingprocess.Config{RuntimeID: cfg.RuntimeID})
	default:
		return nil, fmt.Errorf("localdriver: unsupported infrastructure %q", cfg.Infrastructure)
	}
	return &Driver{
		cfg:      cfg,
		driver:   drv,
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

// ArtifactTarget is TargetLocal: Piper's own artifact resolver (see
// service_api.go's resolveServiceModel/resolveModelURI) fully resolves the
// model to a local host path before Deploy is ever called — s3/http(s)
// downloads happen there, not in this driver. This mirrors "bare-metal
// drivers return TargetLocal" from pkg/serving/driver.go's doc comment.
func (d *Driver) ArtifactTarget() artifact.Target { return artifact.TargetLocal }

// Deploy reserves the service slot and starts the runtime, then launches a
// background health check — Manager.Deploy is fully synchronous, so the
// fast path here must itself return status=starting and only report
// "running" asynchronously once the health check passes.
func (d *Driver) Deploy(ctx context.Context, spec serving.ModelService, art artifact.Resolved, yamlStr string) (*serving.Service, error) {
	projectID := spec.Metadata.ProjectID
	name := spec.Metadata.Name
	rt := spec.Spec.Run
	if len(rt.Command) == 0 {
		return nil, fmt.Errorf("localdriver: run.command must not be empty")
	}
	if rt.Port == 0 {
		return nil, fmt.Errorf("localdriver: run.port must be set")
	}
	if err := serving.ValidateDirectPlacement(spec, d.cfg.Infrastructure); err != nil {
		return nil, fmt.Errorf("localdriver: %w", err)
	}

	key := serviceKey(projectID, name)
	d.mu.Lock()
	if _, exists := d.services[key]; exists {
		d.mu.Unlock()
		return nil, fmt.Errorf("service %q is already active", name)
	}
	d.nextGen++
	gen := d.nextGen
	d.services[key] = &activeService{projectID: projectID, name: name, gen: gen}
	d.mu.Unlock()

	modelDir := art.LocalPath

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
	// (highest precedence). Docker sees the read-only container mount path;
	// baremetal sees the original host path.
	modelEnvDir := modelDir
	if d.cfg.Infrastructure == "docker" {
		modelEnvDir = servingdriver.ContainerModelDir
	}
	deployEnv := map[string]string{"PIPER_MODEL_DIR": modelEnvDir, "PIPER_SERVICE_NAME": name}
	for _, e := range spec.Spec.Options.Env {
		if e.ValueFrom == nil && e.Name != "" && e.Value != "" {
			deployEnv[e.Name] = e.Value
		}
	}
	var resolvedEnv []string
	if d.cfg.EnvResolver != nil && len(spec.Spec.Options.Env) > 0 {
		var err error
		resolvedEnv, err = d.cfg.EnvResolver(ctx, projectID, spec.Spec.Options.Env)
		if err != nil {
			d.removeService(key, gen)
			return nil, fmt.Errorf("serving env resolution: %w", err)
		}
		for _, kv := range resolvedEnv {
			if idx := strings.IndexByte(kv, '='); idx > 0 {
				deployEnv[kv[:idx]] = kv[idx+1:]
			}
		}
	}

	rn := runtimeName(projectID, name)
	var buffered logsink.LogSink
	if d.cfg.LogClient != nil {
		buffered = logsink.NewBufferedLogSink(projectID, d.cfg.LogClient)
	}
	tail := newTailSink(buffered)
	var sink logsink.LogSink = tail
	if values := logsink.ValuesFromEnv(resolvedEnv); len(values) > 0 {
		sink = logsink.NewRedactingSink(tail, values)
	}

	endpoint, err := d.driver.Deploy(ctx, servingdriver.DeployRequest{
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
		LogSink:     sink,
		OnExit: func(status string) {
			d.mu.Lock()
			svc := d.services[key]
			current := svc != nil && svc.gen == gen
			reason := ""
			if current {
				if svc.exitAs != "" {
					status, reason = svc.exitAs, svc.exitReason
				}
				delete(d.services, key)
			}
			d.mu.Unlock()
			if current {
				if status == serving.StatusFailed && reason == "" {
					reason = exitReason(tail.lastLine())
				}
				d.report(projectID, name, status, reason, "")
			}
		},
	})
	if err != nil {
		d.removeService(key, gen)
		return nil, err
	}

	healthPath := rt.HealthPath
	if healthPath == "" {
		healthPath = "/"
	}
	healthTimeout := d.cfg.HealthCheckTimeout
	if healthTimeout <= 0 {
		healthTimeout = 30 * time.Second
	}
	go func() {
		if err := iprocess.WaitReady(context.Background(), endpoint+healthPath, healthTimeout); err != nil {
			slog.Warn("localdriver: serving health check timed out", "name", name, "endpoint", endpoint)
			reason := fmt.Sprintf("health check %s did not succeed within %s", healthPath, healthTimeout)
			if last := tail.lastLine(); last != "" {
				reason += "; last output: " + last
			}
			if d.failDeploy(key, gen, reason) {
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
		if d.updateEndpoint(key, gen) {
			d.report(projectID, name, serving.StatusRunning, "", endpoint)
		}
	}()

	return &serving.Service{
		Name:      name,
		ProjectID: projectID,
		Artifact:  artifactLabel(spec),
		Status:    serving.StatusStarting,
		Endpoint:  endpoint,
		RuntimeID: d.cfg.RuntimeID,
		YAML:      yamlStr,
	}, nil
}

// Stop releases the active slot before returning so Manager can immediately
// redeploy. Manager persists the stopped status; a late OnExit from this
// generation must not affect the replacement.
func (d *Driver) Stop(ctx context.Context, svc *serving.Service) error {
	key := serviceKey(svc.ProjectID, svc.Name)
	d.mu.Lock()
	active := d.services[key]
	d.mu.Unlock()
	if err := d.driver.Stop(ctx, runtimeName(svc.ProjectID, svc.Name)); err != nil {
		return err
	}
	if active != nil {
		d.removeService(key, active.gen)
	}
	return nil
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
		endpoint := fmt.Sprintf("http://127.0.0.1:%d", rec.Port)
		d.mu.Lock()
		d.nextGen++
		gen := d.nextGen
		d.services[key] = &activeService{projectID: rec.ProjectID, name: rec.Name, gen: gen}
		d.mu.Unlock()
		d.report(rec.ProjectID, rec.Name, serving.StatusRunning, "", endpoint)

		return func(status string) {
			d.mu.Lock()
			svc := d.services[key]
			current := svc != nil && svc.gen == gen
			if current {
				delete(d.services, key)
			}
			d.mu.Unlock()
			if current {
				d.report(rec.ProjectID, rec.Name, status, recoveredExitReason(status), "")
			}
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

func (d *Driver) removeService(key string, gen uint64) {
	d.mu.Lock()
	if svc := d.services[key]; svc != nil && svc.gen == gen {
		delete(d.services, key)
	}
	d.mu.Unlock()
}

// updateEndpoint confirms gen is still current without mutating anything
// (the endpoint itself is only carried through to ReportStatus, there is no
// local record of it to update).
func (d *Driver) updateEndpoint(key string, gen uint64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	svc := d.services[key]
	return svc != nil && svc.gen == gen
}

// failDeploy marks the active service's next OnExit report as "failed"
// (instead of whatever the runtime's natural exit status would be) and
// confirms gen is still current.
func (d *Driver) failDeploy(key string, gen uint64, reason string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	svc := d.services[key]
	if svc == nil || svc.gen != gen {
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

func artifactLabel(spec serving.ModelService) string {
	if spec.Spec.Model.FromArtifact != nil {
		return spec.Spec.Model.FromArtifact.Step + "/" + spec.Spec.Model.FromArtifact.Artifact
	}
	return spec.Spec.Model.FromURI
}

var _ serving.Driver = (*Driver)(nil)
