// Package localdriver implements notebook.Driver for the runtimes on the Piper
// host, docker and baremetal. It knows what a notebook runs, with which port and on
// which volume; hostserver.Runtime has its life, which is that of a service too.
//
// K8s is implemented by the sibling localdriver/k8s package.
package localdriver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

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
	PortRange     string
	EnvResolver   EnvResolver
	ReportStatus  func(projectID, name string, r notebook.StatusReport) error
}

// Driver implements notebook.Driver. Call Recover once at startup.
type Driver struct {
	cfg     Config
	runtime *hostserver.Runtime
	startMu sync.Mutex // from choosing a port until runtime knows it
}

var _ notebook.Driver = (*Driver)(nil)

func New(cfg Config) *Driver {
	return &Driver{cfg: cfg, runtime: hostserver.New(cfg.Engine, func(s hostserver.Server, status, reason string) error {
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

	d.startMu.Lock()
	defer d.startMu.Unlock()
	port, err := d.freePort()
	if err != nil {
		return nil, err
	}
	server := hostserver.Server{ProjectID: projectID, Name: name, Port: port, ReadyPath: req.BaseURL + "api"}
	if err := d.runtime.Start(server, func(ctx context.Context) (hostserver.Launch, error) {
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
	}); err != nil {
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

// freePort returns a port of the range that no active notebook has and nothing on
// this host listens on.
func (d *Driver) freePort() (int, error) {
	portRange := d.cfg.PortRange
	if portRange == "" {
		portRange = "8888-9900"
	}
	start, end, err := parsePortRange(portRange)
	if err != nil {
		return 0, err
	}
	used := map[int]bool{}
	for _, s := range d.runtime.Active() {
		used[s.Port] = true
	}
	for port := start; port <= end; port++ {
		if !used[port] && portFree(port) {
			return port, nil
		}
	}
	return 0, fmt.Errorf("no available port in range %s", portRange)
}

// portProbes are the binds portFree tries. Docker publishes a notebook on
// every interface and a process notebook binds loopback, so a port counts as
// free only when the IPv4 wildcard, IPv4 loopback and IPv6 wildcard binds
// all succeed. Probing loopback alone is not enough: on macOS (BSD bind
// rules with SO_REUSEADDR) a 127.0.0.1 bind succeeds while another socket,
// such as the server's own workload listener on ":port", holds the wildcard.
var portProbes = []struct{ network, host string }{
	{"tcp4", "0.0.0.0"},
	{"tcp4", "127.0.0.1"},
	{"tcp6", "::"},
}

// portFree reports whether nothing on this host listens on port. A host
// without IPv6 skips the IPv6 probe; any other bind error means in use.
func portFree(port int) bool {
	for _, probe := range portProbes {
		ln, err := net.Listen(probe.network, net.JoinHostPort(probe.host, strconv.Itoa(port)))
		if err != nil {
			if probe.network == "tcp6" && !errors.Is(err, syscall.EADDRINUSE) {
				continue
			}
			return false
		}
		_ = ln.Close()
	}
	return true
}

func parsePortRange(s string) (int, int, error) {
	parts := strings.SplitN(s, "-", 2)
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid port_range %q: expected START-END", s)
	}
	start, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	end, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || start <= 0 || end < start {
		return 0, 0, fmt.Errorf("invalid port_range %q", s)
	}
	return start, end, nil
}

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
