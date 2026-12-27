// Package localdriver implements notebook.Driver for the runtimes on the Piper
// host, docker and baremetal. It knows what a notebook runs, with which port and on
// which volume; hostserver.Runtime has its life, which is that of a service too.
//
// K8s is implemented by the sibling localdriver/k8s package.
package localdriver

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/notebookdriver"
	"github.com/loykin/piper/internal/redact"
	"github.com/loykin/piper/internal/workloadlog"
)

// EnvResolver resolves manifest.EnvVar entries (including credentialRef)
// into "KEY=value" strings. It stays at this direct-runtime boundary to avoid
// coupling the notebook domain to a transport or another workload domain.
type EnvResolver func(ctx context.Context, projectID string, env []manifest.EnvVar) ([]string, error)

// Config configures the driver. The composition root picks Engine and the Driver
// that starts notebook servers on it. EnvResolver is optional.
type Config struct {
	Engine        hostserver.Engine
	Driver        notebookdriver.Driver
	NotebooksRoot string
	PortRange     string // "START-END"; empty: 8888-9900
	EnvResolver   EnvResolver
	ReportStatus  func(projectID, name string, r notebook.StatusReport) error
}

// Driver implements notebook.Driver. Call Recover once at startup.
type Driver struct {
	cfg     Config
	runtime *hostserver.Runtime
}

var _ notebook.Driver = (*Driver)(nil)

func New(cfg Config) *Driver {
	if cfg.PortRange == "" {
		cfg.PortRange = "8888-9900"
	}
	return &Driver{cfg: cfg, runtime: hostserver.New(cfg.Engine, cfg.PortRange, func(s hostserver.Server, status, reason string) error {
		return cfg.ReportStatus(s.ProjectID, s.Name, notebook.StatusReport{Status: status, Reason: reason})
	})}
}

func (d *Driver) volumeDir(volumeID string) string {
	abs, _ := filepath.Abs(d.cfg.NotebooksRoot)
	return filepath.Join(abs, volumeID)
}

// ValidateSpec implements notebook.Driver with the backend's rules.
func (d *Driver) ValidateSpec(spec notebook.Notebook) error { return d.cfg.Driver.ValidateSpec(spec) }

// ValidateNewVolume implements notebook.Driver: a new volume is a host
// directory, which needs nothing from the spec.
func (d *Driver) ValidateNewVolume(notebook.Notebook) error { return nil }

// ProvisionVolume creates the host work directory backing vol.
// File access is selected through the configured WorkspaceReader.
func (d *Driver) ProvisionVolume(_ context.Context, vol *notebook.NotebookVolume, _ notebook.Notebook) error {
	if vol.ID == "" {
		return fmt.Errorf("localdriver: volume id is required")
	}
	dir := d.volumeDir(vol.ID)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("localdriver: create volume dir: %w", err)
	}
	vol.WorkDir = dir
	slog.Info("notebook volume provisioned", "volume_id", vol.ID, "dir", dir)
	return nil
}

// DeprovisionVolume removes the host work directory backing vol.
func (d *Driver) DeprovisionVolume(_ context.Context, vol *notebook.NotebookVolume) error {
	if vol.ID == "" {
		return nil
	}
	dir := d.volumeDir(vol.ID)
	absRoot, _ := filepath.Abs(d.cfg.NotebooksRoot)
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("invalid work_dir: %w", err)
	}
	rel, err := filepath.Rel(absRoot, absDir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return fmt.Errorf("work_dir is outside notebooks root")
	}
	if err := os.RemoveAll(absDir); err != nil {
		return err
	}
	slog.Info("notebook volume deleted", "volume_id", vol.ID, "dir", absDir)
	return nil
}

// Start implements notebook.Driver: it returns what the server will have, and its
// state is reported from then on.
func (d *Driver) Start(_ context.Context, spec notebook.Notebook, vol *notebook.NotebookVolume, _ string) (*notebook.NotebookServer, error) {
	projectID, name := spec.Metadata.ProjectID, spec.Metadata.Name
	if projectID == "" {
		return nil, fmt.Errorf("localdriver: project_id is required")
	}
	if name == "" {
		return nil, fmt.Errorf("localdriver: metadata.name is required")
	}
	if vol == nil || vol.WorkDir == "" && vol.ID == "" {
		return nil, fmt.Errorf("localdriver: volume is required")
	}
	workDir := vol.WorkDir
	if workDir == "" {
		workDir = d.volumeDir(vol.ID)
	}
	req := notebookdriver.RunRequest{
		Spec: spec, WorkDir: workDir, Token: uuid.New().String(),
		BaseURL: fmt.Sprintf("/projects/%s/notebooks/%s/proxy/", projectID, name),
	}

	server, err := d.runtime.Start(hostserver.Server{ProjectID: projectID, Name: name, ReadyPath: req.BaseURL + "api"}, func(ctx context.Context, server hostserver.Server) (hostserver.Launch, error) {
		if err := os.MkdirAll(workDir, 0755); err != nil {
			return hostserver.Launch{}, err
		}
		var err error
		if req.ExtraEnv, err = d.notebookEnv(ctx, projectID, spec); err != nil {
			return hostserver.Launch{}, err
		}
		return hostserver.Launch{
			Run: func(ctx context.Context, onExit func(hostserver.Exit)) error {
				return d.cfg.Driver.Run(ctx, server, req, onExit)
			},
			Secrets: append(redact.ValuesFromEnv(req.ExtraEnv), req.Token),
		}, nil
	})
	if err != nil {
		return nil, fmt.Errorf("notebook %w", err)
	}
	return &notebook.NotebookServer{
		Token:    req.Token,
		WorkDir:  workDir,
		Endpoint: server.Endpoint(),
		Env:      d.cfg.Driver.Env(spec, workDir),
	}, nil
}

// notebookEnv returns the notebook's options.env as "KEY=value".
func (d *Driver) notebookEnv(ctx context.Context, projectID string, spec notebook.Notebook) ([]string, error) {
	var resolved []string
	if d.cfg.EnvResolver != nil && len(spec.Spec.Options.Env) > 0 {
		var err error
		if resolved, err = d.cfg.EnvResolver(ctx, projectID, spec.Spec.Options.Env); err != nil {
			return nil, err
		}
	}
	return buildNotebookEnv(spec.Spec.Options.Env, resolved), nil
}

// Logs implements notebook.Driver. It masks the values of the notebook's env and
// its token, which the server prints with its start arguments.
func (d *Driver) Logs(ctx context.Context, nb *notebook.NotebookServer, cursor string, follow bool, emit func(workloadlog.Line) error) error {
	secrets := func() ([]string, error) {
		// Not notebook.Parse: a rule that is newer than the notebook must not
		// hide its log.
		var spec notebook.Notebook
		if err := yaml.Unmarshal([]byte(nb.YAML), &spec); err != nil {
			return nil, fmt.Errorf("read the stored YAML: %w", err)
		}
		env, err := d.notebookEnv(ctx, nb.ProjectID, spec)
		if err != nil {
			return nil, fmt.Errorf("notebook env resolution: %w", err)
		}
		return append(redact.ValuesFromEnv(env), nb.Token), nil
	}
	return d.runtime.Logs(ctx, nb.ProjectID, nb.Name, cursor, follow, workloadlog.Masked(emit, secrets))
}

// RemoveLog implements notebook.Driver.
func (d *Driver) RemoveLog(_ context.Context, nb *notebook.NotebookServer) error {
	return d.runtime.RemoveLog(nb.ProjectID, nb.Name)
}

// Stop implements notebook.Driver.
func (d *Driver) Stop(ctx context.Context, nb *notebook.NotebookServer) error {
	return d.runtime.Stop(ctx, nb.ProjectID, nb.Name)
}

// Recover takes over the notebook servers that a former Piper started.
func (d *Driver) Recover(ctx context.Context) error { return d.runtime.Recover(ctx) }

// buildNotebookEnv merges plain (non-secret) options env with already
// resolved secret env, skipping ValueFrom placeholders (those are what
// EnvResolver resolves into resolvedEnv).
func buildNotebookEnv(optionsEnv []manifest.EnvVar, resolvedEnv []string) []string {
	out := make([]string, 0, len(optionsEnv)+len(resolvedEnv))
	for _, e := range optionsEnv {
		if e.ValueFrom != nil {
			continue
		}
		if e.Name != "" && e.Value != "" {
			out = append(out, e.Name+"="+e.Value)
		}
	}
	out = append(out, resolvedEnv...)
	return out
}
