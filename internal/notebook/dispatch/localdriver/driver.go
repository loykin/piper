// Package localdriver implements notebook.Driver directly in-process for
// docker and baremetal (process) runtimes — no remote runtime/tunnel
// involved, mirroring the Pipeline direct-runtime treatment (docs/architecture/execution-model.md).
//
// K8s is implemented by the sibling localdriver/k8s package at the higher
// notebook.Driver boundary because StatefulSet/PVC lifecycle does not fit
// the docker/process driver's process-like contract.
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

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
	notebookdriver "github.com/loykin/piper/internal/notebook/notebookdriver"
	iprocess "github.com/loykin/piper/internal/process"
	"github.com/loykin/piper/internal/redact"
	"github.com/loykin/piper/internal/workloadlog"
)

// EnvResolver resolves manifest.EnvVar entries (including credentialRef)
// into "KEY=value" strings. It stays at this direct-runtime boundary to avoid
// coupling the notebook domain to a transport or another workload domain.
type EnvResolver func(ctx context.Context, projectID string, env []manifest.EnvVar) ([]string, error)

// Config configures a direct, in-process notebook driver.
type Config struct {
	// Driver is the backend that runs notebook servers on this host
	// (notebookdriver/docker or notebookdriver/process), picked by the
	// composition root. Required.
	Driver        notebookdriver.Driver
	NotebooksRoot string
	PortRange     string
	// EnvResolver expands credentialRef entries in spec.Options.Env. Optional.
	EnvResolver EnvResolver
	// ReportStatus delivers an async status update once a backgrounded
	// Start actually completes or fails, called in-process instead of over a
	// tunnel. Required.
	ReportStatus func(projectID, name string, r notebook.StatusReport) error
}

type activeNotebook struct {
	projectID string
	name      string
	port      int
	gen       uint64 // distinguishes stale OnExit callbacks from a superseded start
	stopping  bool   // Stop ends it, however the runtime calls that end
	interrupt context.CancelFunc
	started   chan struct{} // closed when the start is over or interrupted
}

// Driver implements notebook.Driver directly against a local
// notebookdriver.Driver (docker or process). Call Recover once at startup
// to reattach to notebooks that survived a restart.
type Driver struct {
	cfg    Config
	driver notebookdriver.Driver

	mu            sync.Mutex
	notebooks     map[string]*activeNotebook // "projectID:name" → active
	reservedPorts map[int]struct{}
	nextGen       uint64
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
		cfg:           cfg,
		driver:        cfg.Driver,
		notebooks:     make(map[string]*activeNotebook),
		reservedPorts: make(map[int]struct{}),
	}, nil
}

func notebookKey(projectID, name string) string { return projectID + ":" + name }

// runtimeName returns a name safe for process supervisors and Docker
// containers. Uses "__" separator since ":" is invalid in many runtime contexts.
func runtimeName(projectID, name string) string {
	if projectID == "" {
		return name
	}
	return projectID + "__" + name
}

func (d *Driver) notebooksRoot() string {
	if d.cfg.NotebooksRoot != "" {
		return d.cfg.NotebooksRoot
	}
	return "notebooks"
}

func (d *Driver) volumeDir(volumeID string) string {
	abs, _ := filepath.Abs(d.notebooksRoot())
	return filepath.Join(abs, volumeID)
}

// ValidateSpec implements notebook.Driver with the backend's rules.
func (d *Driver) ValidateSpec(spec notebook.Notebook) error { return d.driver.ValidateSpec(spec) }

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
	root := d.notebooksRoot()
	absRoot, _ := filepath.Abs(root)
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

// Start reserves a port and registers the notebook as starting, then
// launches the runtime in the background — Manager already runs Start
// itself inside a goroutine and only trusts a later status update (not
// Start's return value) to mark a notebook "running", so this returns fast
// with placeholder info and reports the real outcome async via
// cfg.ReportStatus.
func (d *Driver) Start(_ context.Context, spec notebook.Notebook, vol *notebook.NotebookVolume, yamlStr string) (*notebook.NotebookServer, error) {
	projectID := spec.Metadata.ProjectID
	name := spec.Metadata.Name
	if projectID == "" {
		return nil, fmt.Errorf("localdriver: project_id is required")
	}
	if name == "" {
		return nil, fmt.Errorf("localdriver: metadata.name is required")
	}
	key := notebookKey(projectID, name)

	port, err := d.allocatePort()
	if err != nil {
		return nil, err
	}

	workDir := ""
	if vol != nil {
		workDir = vol.WorkDir
	}
	if workDir == "" {
		if vol == nil || vol.ID == "" {
			d.releasePort(port)
			return nil, fmt.Errorf("localdriver: volume is required when work_dir is empty")
		}
		workDir = d.volumeDir(vol.ID)
	}

	token := uuid.New().String()
	baseURL, endpoint := jupyterBaseURL(projectID, name), localEndpoint(port)

	// Register before starting so a fast-exit OnExit callback cannot race
	// the registration below.
	d.mu.Lock()
	if _, exists := d.notebooks[key]; exists {
		d.mu.Unlock()
		d.releasePort(port)
		return nil, fmt.Errorf("notebook %q is already active", name)
	}
	d.nextGen++
	gen := d.nextGen
	starting, interrupt := context.WithCancel(context.Background())
	started := make(chan struct{})
	d.notebooks[key] = &activeNotebook{projectID: projectID, name: name, port: port, gen: gen, interrupt: interrupt, started: started}
	d.mu.Unlock()

	go func() {
		defer interrupt()
		defer close(started)
		d.startAsync(starting, spec, projectID, name, key, gen, workDir, port, token, baseURL, endpoint, yamlStr)
	}()

	return &notebook.NotebookServer{
		Token:    token,
		WorkDir:  workDir,
		Endpoint: endpoint,
	}, nil
}

func (d *Driver) startAsync(ctx context.Context, spec notebook.Notebook, projectID, name, key string, gen uint64, workDir string, port int, token, baseURL, endpoint, _ string) {
	if err := os.MkdirAll(workDir, 0755); err != nil {
		slog.Error("localdriver: cannot create work dir", "name", name, "err", err)
		d.observed(key, gen, notebook.StatusReport{Status: notebook.StatusFailed, Reason: err.Error()})
		return
	}

	extraEnv, err := d.notebookEnv(ctx, projectID, spec)
	if err != nil {
		slog.Error("localdriver: env resolution failed", "name", name, "err", err)
		d.observed(key, gen, notebook.StatusReport{Status: notebook.StatusFailed, Reason: err.Error()})
		return
	}

	rn := runtimeName(projectID, name)
	logRuntimeStart(rn, workDir, port)

	started, err := d.driver.Start(ctx, notebookdriver.StartRequest{
		RuntimeName: rn,
		ProjectID:   projectID,
		Name:        name,
		Spec:        spec,
		WorkDir:     workDir,
		Port:        port,
		Token:       token,
		BaseURL:     baseURL,
		ExtraEnv:    extraEnv,
		OnExit: func(status, lastLine string) {
			d.observed(key, gen, exitReport(status, redact.Values(lastLine, append(redact.ValuesFromEnv(extraEnv), token))))
		},
	})
	if err != nil {
		slog.Error("localdriver: start failed", "name", name, "err", err)
		d.observed(key, gen, notebook.StatusReport{Status: notebook.StatusFailed, Reason: err.Error()})
		return
	}

	statusToken := started.Token
	if statusToken == "" {
		statusToken = token
	}
	d.observed(key, gen, notebook.StatusReport{
		Status: notebook.StatusStarting, Endpoint: endpoint, WorkDir: workDir,
		Token: statusToken, PID: started.PID, Env: started.EnvPath,
	})
	d.awaitReady(ctx, projectID, name, key, gen, port)
}

// awaitReady reports the server running once Jupyter answers. It gives up when
// ctx ends, because the server was stopped or has exited, and at no other time:
// what the workload installs first has no time limit.
func (d *Driver) awaitReady(ctx context.Context, projectID, name, key string, gen uint64, port int) {
	if err := iprocess.WaitReady(ctx, localEndpoint(port)+jupyterBaseURL(projectID, name)+"api"); err == nil {
		d.observed(key, gen, notebook.StatusReport{Status: notebook.StatusRunning})
	}
}

func jupyterBaseURL(projectID, name string) string {
	return fmt.Sprintf("/projects/%s/notebooks/%s/proxy/", projectID, name)
}

func localEndpoint(port int) string { return fmt.Sprintf("http://127.0.0.1:%d", port) }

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
	return d.driver.Logs(ctx, runtimeName(nb.ProjectID, nb.Name), cursor, follow, workloadlog.Masked(emit, secrets))
}

// RemoveLog implements notebook.Driver.
func (d *Driver) RemoveLog(_ context.Context, nb *notebook.NotebookServer) error {
	return d.driver.RemoveLog(runtimeName(nb.ProjectID, nb.Name))
}

// observed reports what the runtime did with run gen, unless that run is over.
// It holds mu, so nothing follows Stop's own report.
func (d *Driver) observed(key string, gen uint64, r notebook.StatusReport) {
	d.mu.Lock()
	defer d.mu.Unlock()
	nb := d.notebooks[key]
	over := r.Status == notebook.StatusStopped || r.Status == notebook.StatusFailed
	if nb == nil || nb.gen != gen || (nb.stopping && !over) {
		return
	}
	if over {
		nb.interrupt()
		if nb.stopping {
			r = notebook.StatusReport{Status: notebook.StatusStopped}
		}
		delete(d.notebooks, key)
		delete(d.reservedPorts, nb.port)
	}
	d.report(nb.projectID, nb.name, r)
}

// exitReport describes a notebook server that exited on its own. lastLine is
// the end of its log, if this Piper started it.
func exitReport(status, lastLine string) notebook.StatusReport {
	r := notebook.StatusReport{Status: status}
	if status == notebook.StatusFailed {
		r.Reason = "notebook server exited with an error; see its logs"
		if lastLine != "" {
			r.Reason = "notebook server exited; last output: " + lastLine
		}
	}
	return r
}

func (d *Driver) report(projectID, name string, r notebook.StatusReport) {
	if err := d.cfg.ReportStatus(projectID, name, r); err != nil {
		slog.Warn("localdriver: report status failed", "name", name, "status", r.Status, "err", err)
	}
}

// Stop implements notebook.Driver. It ends a start that is still under way
// first, so that nothing can come up after it. The backends remove the container or
// process when they stop it.
func (d *Driver) Stop(ctx context.Context, nb *notebook.NotebookServer) error {
	key := notebookKey(nb.ProjectID, nb.Name)
	d.mu.Lock()
	active := d.notebooks[key]
	if active != nil {
		active.stopping = true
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
	if err := d.driver.Stop(ctx, runtimeName(nb.ProjectID, nb.Name)); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if active != nil && d.notebooks[key] == active {
		delete(d.notebooks, key)
		delete(d.reservedPorts, active.port)
	}
	return d.cfg.ReportStatus(nb.ProjectID, nb.Name, notebook.StatusReport{Status: notebook.StatusStopped})
}

// Recover reattaches to notebooks that survived a process restart. Call
// once at startup (the remote-runtime path never had an in-process
// equivalent to wire since it's the same concern as any driver's Recover —
// see the Recover contract for pipeline drivers in docs/playbooks/backend/runtime-drivers.md).
func (d *Driver) Recover(ctx context.Context) error {
	recoverable, ok := d.driver.(notebookdriver.Recoverable)
	if !ok {
		return nil
	}
	onRecovered := func(rec notebookdriver.RecoveredHandle) func(status string) {
		key := notebookKey(rec.ProjectID, rec.Name)
		d.mu.Lock()
		d.nextGen++
		gen := d.nextGen
		starting, interrupt := context.WithCancel(context.Background())
		started := make(chan struct{})
		d.notebooks[key] = &activeNotebook{projectID: rec.ProjectID, name: rec.Name, port: rec.Port, gen: gen, interrupt: interrupt, started: started}
		if rec.Port > 0 {
			d.reservedPorts[rec.Port] = struct{}{}
		}
		d.mu.Unlock()

		// Found, but it may still be installing.
		go func() {
			defer interrupt()
			defer close(started)
			d.awaitReady(starting, rec.ProjectID, rec.Name, key, gen, rec.Port)
		}()
		return func(status string) {
			d.observed(key, gen, exitReport(status, ""))
		}
	}
	onTerminal := func(rec notebookdriver.RecoveredHandle, status string) {
		key := notebookKey(rec.ProjectID, rec.Name)
		d.mu.Lock()
		_, active := d.notebooks[key]
		d.mu.Unlock()
		if !active {
			d.report(rec.ProjectID, rec.Name, exitReport(status, ""))
		}
	}
	return recoverable.Recover(ctx, onRecovered, onTerminal)
}

func (d *Driver) allocatePort() (int, error) {
	portRange := d.cfg.PortRange
	if portRange == "" {
		portRange = "8888-9900"
	}
	start, end, err := parsePortRange(portRange)
	if err != nil {
		return 0, err
	}

	d.mu.Lock()
	used := make(map[int]bool, len(d.notebooks))
	for _, nb := range d.notebooks {
		used[nb.port] = true
	}
	for port := range d.reservedPorts {
		used[port] = true
	}
	d.mu.Unlock()

	for port := start; port <= end; port++ {
		if used[port] {
			continue
		}
		if portFree(port) {
			d.mu.Lock()
			if _, already := d.reservedPorts[port]; already {
				d.mu.Unlock()
				continue
			}
			d.reservedPorts[port] = struct{}{}
			d.mu.Unlock()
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

func (d *Driver) releasePort(port int) {
	if port <= 0 {
		return
	}
	d.mu.Lock()
	delete(d.reservedPorts, port)
	d.mu.Unlock()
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

func logRuntimeStart(name, workDir string, port int) {
	slog.Info("notebook runtime starting", "name", name, "work_dir", workDir, "port", port)
}

var _ notebook.Driver = (*Driver)(nil)
