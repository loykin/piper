// Package host implements folderserver.Driver for the runtimes on the Piper
// host, docker and baremetal. It knows what a server runs; hostserver.Runtime
// has its life, which is that of a notebook server too.
package host

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/redact"
	"github.com/loykin/piper/internal/workloadlog"
)

// readyTimeout is how long a server has to answer its health path after its
// start: the K8s driver's limit.
const readyTimeout = 10 * time.Minute

// EnvResolver resolves manifest.EnvVar entries (including credentialRef)
// into "KEY=value" strings.
type EnvResolver func(ctx context.Context, projectID string, env []manifest.EnvVar) ([]string, error)

// Config configures an instance of the driver. The composition root picks Engine,
// which sees only this instance's servers, and the Backend that starts them on it.
// EnvResolver is optional.
type Config struct {
	Engine       hostserver.Engine
	Backend      Backend
	PortRange    string // "START-END", for a server without a port
	EnvResolver  EnvResolver
	ReportStatus func(projectID, name, status, reason string) error
}

// Driver implements folderserver.Driver. Call Recover once at startup.
type Driver struct {
	cfg     Config
	runtime *hostserver.Runtime
}

var _ folderserver.Driver = (*Driver)(nil)

func New(cfg Config) *Driver {
	return &Driver{cfg: cfg, runtime: hostserver.New(cfg.Engine, cfg.PortRange, func(s hostserver.Server, status, reason string) error {
		return cfg.ReportStatus(s.ProjectID, s.Name, status, reason)
	})}
}

// ValidateSpec implements folderserver.Driver with the backend's rules.
func (d *Driver) ValidateSpec(spec folderserver.Spec) error {
	return d.cfg.Backend.ValidateSpec(spec.Driver)
}

// Deploy implements folderserver.Driver.
func (d *Driver) Deploy(ctx context.Context, spec folderserver.Spec) (folderserver.Placement, error) {
	if len(spec.Command) == 0 {
		return folderserver.Placement{}, fmt.Errorf("run.command must not be empty")
	}
	server := hostserver.Server{ProjectID: spec.ProjectID, Name: spec.Name, Port: spec.Port, ReadyPath: spec.HealthPath}
	if server.ReadyPath == "" {
		server.ReadyPath = "/"
	}

	resolved, err := d.resolveEnv(ctx, server.ProjectID, spec.Options)
	if err != nil {
		return folderserver.Placement{}, err
	}
	server, err = d.runtime.Start(server, func(_ context.Context, server hostserver.Server) (hostserver.Launch, error) {
		// Merge: base system vars <- plain options.env <- pre-resolved secrets
		// (highest precedence). The composed planner (access.HostFolders) gives
		// the host folder; this driver never downloads anything.
		env := spec.Env(d.cfg.Backend.FolderPath(spec.Folder.HostDir, spec.MountPath), server.Port)
		for _, e := range spec.Options.Env {
			if e.ValueFrom == nil && e.Name != "" && e.Value != "" {
				env[e.Name] = e.Value
			}
		}
		for _, kv := range resolved {
			if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
				env[k] = v
			}
		}
		req := RunRequest{Driver: spec.Driver, Command: spec.Command, Env: env, HostDir: spec.Folder.HostDir, MountPath: spec.MountPath}
		return hostserver.Launch{
			Run: func(ctx context.Context, onExit func(hostserver.Exit)) error {
				return d.cfg.Backend.Run(ctx, server, req, onExit)
			},
			Secrets:      redact.ValuesFromEnv(resolved),
			ReadyTimeout: readyTimeout,
		}, nil
	})
	if err != nil {
		return folderserver.Placement{}, fmt.Errorf("server %w", err)
	}
	return folderserver.Placement{Endpoint: server.Endpoint()}, nil
}

// resolveEnv returns the credentials of options.env as "KEY=value".
func (d *Driver) resolveEnv(ctx context.Context, projectID string, options manifest.SpecOptions) ([]string, error) {
	if d.cfg.EnvResolver == nil || len(options.Env) == 0 {
		return nil, nil
	}
	env, err := d.cfg.EnvResolver(ctx, projectID, options.Env)
	if err != nil {
		return nil, fmt.Errorf("env resolution: %w", err)
	}
	return env, nil
}

// Logs implements folderserver.Driver. It masks the server's credentials.
func (d *Driver) Logs(ctx context.Context, s folderserver.Server, cursor string, follow bool, emit func(workloadlog.Line) error) error {
	secrets := func() ([]string, error) {
		options, _, err := s.Blocks()
		if err != nil {
			return nil, err
		}
		env, err := d.resolveEnv(ctx, s.ProjectID, options)
		return redact.ValuesFromEnv(env), err
	}
	return d.runtime.Logs(ctx, s.ProjectID, s.Name, cursor, follow, workloadlog.Masked(emit, secrets))
}

// RemoveLog implements folderserver.Driver.
func (d *Driver) RemoveLog(_ context.Context, s folderserver.Server) error {
	return d.runtime.RemoveLog(s.ProjectID, s.Name)
}

// Stop implements folderserver.Driver.
func (d *Driver) Stop(ctx context.Context, s folderserver.Server) error {
	return d.runtime.Stop(ctx, s.ProjectID, s.Name)
}

// Recover takes over the servers that a former Piper started.
func (d *Driver) Recover(ctx context.Context) error { return d.runtime.Recover(ctx) }
