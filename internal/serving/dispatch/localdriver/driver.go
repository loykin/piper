// Package localdriver implements serving.Driver for the runtimes on the Piper
// host, docker and baremetal. It knows what a service runs; hostserver.Runtime
// has its life, which is that of a notebook server too.
//
// K8s is implemented by the sibling localdriver/k8s package.
package localdriver

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/redact"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/serving/servingdriver"
	"github.com/loykin/piper/internal/workloadlog"
)

// readyTimeout is how long a service has to answer its health path after its
// start: the K8s driver's limit.
const readyTimeout = 10 * time.Minute

// portRange is where a service without run.port gets one. It is below the ports
// the operating system gives to outgoing connections, which could take it while
// the model loads.
const portRange = "20000-29999"

// EnvResolver resolves manifest.EnvVar entries (including credentialRef)
// into "KEY=value" strings.
type EnvResolver func(ctx context.Context, projectID string, env []manifest.EnvVar) ([]string, error)

// Config configures the driver. The composition root picks Engine and the Driver
// that starts services on it. EnvResolver is optional.
type Config struct {
	Engine       hostserver.Engine
	Driver       servingdriver.Driver
	EnvResolver  EnvResolver
	ReportStatus func(projectID, name, status, reason string) error
}

// Driver implements serving.Driver. Call Recover once at startup.
type Driver struct {
	cfg     Config
	runtime *hostserver.Runtime
}

var _ serving.Driver = (*Driver)(nil)

func New(cfg Config) *Driver {
	return &Driver{cfg: cfg, runtime: hostserver.New(cfg.Engine, portRange, func(s hostserver.Server, status, reason string) error {
		return cfg.ReportStatus(s.ProjectID, s.Name, status, reason)
	})}
}

// ValidateSpec implements serving.Driver with the backend's rules.
func (d *Driver) ValidateSpec(spec serving.ModelService) error {
	return d.cfg.Driver.ValidateSpec(spec.Spec.Driver)
}

// Deploy implements serving.Driver: it returns the service as starting, and its
// state is reported from then on.
func (d *Driver) Deploy(ctx context.Context, spec serving.ModelService, model serving.ResolvedModel, yamlStr string) (*serving.Service, error) {
	run := spec.Spec.Run
	if len(run.Command) == 0 {
		return nil, fmt.Errorf("localdriver: run.command must not be empty")
	}
	server := hostserver.Server{ProjectID: spec.Metadata.ProjectID, Name: spec.Metadata.Name, Port: run.Port, ReadyPath: run.HealthPath}
	if server.ReadyPath == "" {
		server.ReadyPath = "/"
	}

	resolved, err := d.resolveEnv(ctx, server.ProjectID, spec)
	if err != nil {
		return nil, err
	}
	server, err = d.runtime.Start(server, func(_ context.Context, server hostserver.Server) (hostserver.Launch, error) {
		// Merge: base system vars <- plain options.env <- pre-resolved secrets
		// (highest precedence). PIPER_MODEL_DIR is where the backend serves the
		// folder. The composed model planner (access.HostModels) gives the host
		// folder; this driver never downloads anything.
		env := serving.WorkloadEnv(spec, d.cfg.Driver.ModelDir(model.HostDir), server.Port)
		for _, e := range spec.Spec.Options.Env {
			if e.ValueFrom == nil && e.Name != "" && e.Value != "" {
				env[e.Name] = e.Value
			}
		}
		for _, kv := range resolved {
			if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
				env[k] = v
			}
		}
		req := servingdriver.RunRequest{Driver: spec.Spec.Driver, Command: run.Command, Env: env, ModelDir: model.HostDir}
		return hostserver.Launch{
			Run: func(ctx context.Context, onExit func(hostserver.Exit)) error {
				return d.cfg.Driver.Run(ctx, server, req, onExit)
			},
			Secrets:      redact.ValuesFromEnv(resolved),
			ReadyTimeout: readyTimeout,
		}, nil
	})
	if err != nil {
		return nil, fmt.Errorf("service %w", err)
	}
	return &serving.Service{
		Name:      server.Name,
		ProjectID: server.ProjectID,
		Artifact:  spec.Spec.Model.Label(),
		Status:    serving.StatusStarting,
		Endpoint:  server.Endpoint(),
		YAML:      yamlStr,
	}, nil
}

// resolveEnv returns the credentials of the service's options.env as "KEY=value".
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

// Logs implements serving.Driver. It masks the service's credentials.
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
	return d.runtime.Logs(ctx, svc.ProjectID, svc.Name, cursor, follow, workloadlog.Masked(emit, secrets))
}

// RemoveLog implements serving.Driver.
func (d *Driver) RemoveLog(_ context.Context, svc *serving.Service) error {
	return d.runtime.RemoveLog(svc.ProjectID, svc.Name)
}

// Stop implements serving.Driver.
func (d *Driver) Stop(ctx context.Context, svc *serving.Service) error {
	return d.runtime.Stop(ctx, svc.ProjectID, svc.Name)
}

// Recover takes over the services that a former Piper started.
func (d *Driver) Recover(ctx context.Context) error { return d.runtime.Recover(ctx) }
