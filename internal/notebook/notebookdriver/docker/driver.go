package docker

import (
	"context"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	network_ "github.com/moby/moby/api/types/network"
	dockerclient "github.com/moby/moby/client"

	dockerinfra "github.com/loykin/piper/internal/docker"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/notebookdriver"
)

const (
	dockerNotebookPort   = "8888/tcp"
	dockerNotebookUmask  = "umask 0000"
	dockerManagedLabel   = "piper.managed"
	dockerNotebookLabel  = "piper.notebook"
	dockerProjectLabel   = "piper.project-id"
	dockerRuntimeLabel   = "piper.runtime-name"
	dockerRuntimeIDLabel = "piper.runtime-id"
)

type Config struct {
	Network string
	Volumes []Volume
}

type Volume struct {
	Name          string
	HostPath      string
	ContainerPath string
	ReadOnly      bool
}

type Driver struct {
	runtimeID  string
	cfg        Config
	client     dockerinfra.API
	mu         sync.Mutex
	containers map[string]string // name -> containerID cache; Docker daemon is source of truth
}

func New(cfg Config, runtimeID string) (*Driver, error) {
	if runtimeID == "" {
		return nil, fmt.Errorf("docker notebook runtime requires a stable runtime ID")
	}
	normalized, err := normalizeDockerConfig(cfg)
	if err != nil {
		return nil, err
	}
	cli, err := dockerinfra.NewClient()
	if err != nil {
		return nil, err
	}
	return &Driver{
		runtimeID:  runtimeID,
		cfg:        normalized,
		client:     cli,
		containers: make(map[string]string),
	}, nil
}

func NewWithClient(cfg Config, runtimeID string, cli dockerinfra.API) (*Driver, error) {
	if runtimeID == "" {
		return nil, fmt.Errorf("docker notebook runtime requires a stable runtime ID")
	}
	normalized, err := normalizeDockerConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &Driver{runtimeID: runtimeID, cfg: normalized, client: cli, containers: make(map[string]string)}, nil
}

// ValidateSpec accepts a notebook placed on docker with a driver.docker.image.
func (r *Driver) ValidateSpec(spec notebook.Notebook) error {
	if err := manifest.ValidateRuntimePlacement(spec.Spec.Driver.Placement, manifest.RuntimeDocker); err != nil {
		return err
	}
	if spec.Spec.Driver.Docker == nil || spec.Spec.Driver.Docker.Image == "" {
		return fmt.Errorf("driver.docker.image is required")
	}
	return nil
}

func (r *Driver) Start(ctx context.Context, req notebookdriver.StartRequest) (*notebookdriver.StartedHandle, error) {
	options, err := r.containerCreateOptions(req)
	if err != nil {
		return nil, err
	}
	// The container runs as its image's user (jovyan, uid 1000, for the
	// jupyter images), not the server's uid; on a Linux daemon the bind mount
	// keeps host ownership, so the work dir must be writable by any uid.
	// Files the container creates are owned by that uid on the host.
	if err := os.Chmod(req.WorkDir, 0777); err != nil {
		return nil, fmt.Errorf("make notebook work dir writable: %w", err)
	}
	existing, err := r.findManagedContainer(ctx, req.RuntimeName)
	if err != nil {
		return nil, err
	}
	for _, id := range existing {
		if err := r.removeContainer(ctx, id); err != nil {
			return nil, fmt.Errorf("remove existing notebook container %s: %w", id, err)
		}
	}
	if err := dockerinfra.EnsureImage(ctx, r.client, options.Config.Image); err != nil {
		return nil, err
	}
	created, err := r.client.ContainerCreate(ctx, options)
	if err != nil {
		return nil, fmt.Errorf("create notebook container: %w", err)
	}
	if _, err := r.client.ContainerStart(ctx, created.ID, dockerclient.ContainerStartOptions{}); err != nil {
		_, _ = r.client.ContainerRemove(context.Background(), created.ID, dockerclient.ContainerRemoveOptions{Force: true})
		return nil, fmt.Errorf("start notebook container: %w", err)
	}

	r.mu.Lock()
	r.containers[req.RuntimeName] = created.ID
	r.mu.Unlock()

	// Stream container logs to the LogSink. The goroutine owns the sink's
	// lifetime: it calls Stop() after the stream closes so that all buffered
	// lines are flushed before the sink is torn down.
	if req.LogSink != nil {
		go dockerinfra.StreamLogs(r.client, created.ID, "nb:"+req.Name, "runtime", req.LogSink)
	}

	wait := r.client.ContainerWait(context.Background(), created.ID, dockerclient.ContainerWaitOptions{
		Condition: container.WaitConditionNotRunning,
	})
	go func() {
		status := "stopped"
		select {
		case err := <-wait.Error:
			if err != nil {
				status = "failed"
			}
		case result := <-wait.Result:
			if result.StatusCode != 0 {
				status = "failed"
			}
		}
		_ = r.removeContainer(context.Background(), created.ID)
		r.mu.Lock()
		if r.containers[req.RuntimeName] == created.ID {
			delete(r.containers, req.RuntimeName)
		}
		r.mu.Unlock()
		if req.OnExit != nil {
			req.OnExit(status)
		}
	}()

	endpoint := fmt.Sprintf("http://localhost:%d", req.Port)
	slog.Info("notebook docker container started", "name", req.Name, "container_id", created.ID, "endpoint", endpoint)
	return &notebookdriver.StartedHandle{Endpoint: endpoint, ContainerID: created.ID}, nil
}

func (r *Driver) Stop(ctx context.Context, name string) error {
	r.mu.Lock()
	id, ok := r.containers[name]
	if ok {
		delete(r.containers, name)
	}
	r.mu.Unlock()
	if !ok {
		ids, err := r.findManagedContainer(ctx, name)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		id = ids[0]
	}
	timeout := 10
	// The exit watcher started in Start removes the container once it stops,
	// so a second Stop (Manager.Delete stops, then Remove stops again) can
	// find it listed and lose the race to that removal: it is already gone.
	if _, err := r.client.ContainerStop(ctx, id, dockerclient.ContainerStopOptions{Timeout: &timeout}); err != nil && !strings.Contains(err.Error(), "No such container") {
		return fmt.Errorf("stop notebook container: %w", err)
	}
	return nil
}

func (r *Driver) KillAll(ctx context.Context) error {
	ids, err := r.findManagedContainer(ctx, "")
	if err != nil {
		return err
	}
	r.mu.Lock()
	for _, id := range r.containers {
		ids = append(ids, id)
	}
	r.containers = make(map[string]string)
	r.mu.Unlock()

	seen := make(map[string]bool, len(ids))
	timeout := 3
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		_, _ = r.client.ContainerStop(ctx, id, dockerclient.ContainerStopOptions{Timeout: &timeout})
		if err := r.removeContainer(ctx, id); err != nil {
			slog.Warn("remove notebook container failed", "container_id", id, "err", err)
		}
	}
	return nil
}

func (r *Driver) Status(ctx context.Context, name string) string {
	items, err := r.listManagedContainers(ctx, name)
	if err != nil {
		r.mu.Lock()
		_, tracked := r.containers[name]
		r.mu.Unlock()
		if tracked {
			return notebook.StatusRunning
		}
		return notebook.StatusStopped
	}
	if len(items) == 0 {
		return notebook.StatusStopped
	}
	for _, item := range items {
		if item.State == container.StateRunning || item.State == container.StateRestarting {
			return notebook.StatusRunning
		}
	}
	return notebook.StatusStopped
}

// Recover reconnects to containers left running by a previous runtime instance.
// onRecovered is called synchronously before the exit watcher is attached.
func (r *Driver) Recover(
	ctx context.Context,
	onRecovered func(notebookdriver.RecoveredHandle) func(status string),
	onTerminal func(notebookdriver.RecoveredHandle, string),
) error {
	items, err := r.listManagedContainers(ctx, "")
	if err != nil {
		return err
	}
	for _, item := range items {
		name := item.Labels[dockerNotebookLabel]
		runtimeName := item.Labels[dockerRuntimeLabel]
		if name == "" || runtimeName == "" {
			continue
		}
		rec := notebookdriver.RecoveredHandle{
			ProjectID:   item.Labels[dockerProjectLabel],
			Name:        name,
			RuntimeName: runtimeName,
			Port:        dockerHostPort(item),
		}
		// Docker applies the runtime label filter server-side. Recheck ownership at
		// this boundary so a non-conforming client or daemon response cannot attach
		// another runtime's container to this one.
		if item.Labels[dockerRuntimeIDLabel] != r.runtimeID {
			continue
		}
		id := item.ID
		if item.State == container.StateRunning || item.State == container.StateRestarting {
			r.mu.Lock()
			r.containers[runtimeName] = id
			r.mu.Unlock()
			onExit := onRecovered(rec)
			wait := r.client.ContainerWait(context.Background(), id, dockerclient.ContainerWaitOptions{
				Condition: container.WaitConditionNotRunning,
			})
			go func(runtimeName, containerID string) {
				status := notebook.StatusStopped
				select {
				case err := <-wait.Error:
					if err != nil {
						status = notebook.StatusFailed
					}
				case result := <-wait.Result:
					if result.StatusCode != 0 {
						status = notebook.StatusFailed
					}
				}
				_ = r.removeContainer(context.Background(), containerID)
				r.mu.Lock()
				if r.containers[runtimeName] == containerID {
					delete(r.containers, runtimeName)
				}
				r.mu.Unlock()
				onExit(status)
			}(runtimeName, id)

		} else {
			status := r.containerExitStatus(ctx, id)
			if err := r.removeContainer(ctx, id); err != nil {
				return fmt.Errorf("remove terminal notebook container %s: %w", id, err)
			}
			onTerminal(rec, status)
		}
	}
	return nil
}

func (r *Driver) containerExitStatus(ctx context.Context, id string) string {
	result, err := r.client.ContainerInspect(ctx, id, dockerclient.ContainerInspectOptions{})
	if err == nil && result.Container.State != nil && result.Container.State.ExitCode == 0 {
		return notebook.StatusStopped
	}
	return notebook.StatusFailed
}

func dockerHostPort(item container.Summary) int {
	for _, port := range item.Ports {
		if port.PrivatePort == 8888 && port.Type == "tcp" {
			return int(port.PublicPort)
		}
	}
	return 0
}

func (r *Driver) containerCreateOptions(req notebookdriver.StartRequest) (dockerclient.ContainerCreateOptions, error) {
	ds := req.Spec.Spec.Driver.Docker
	if ds == nil {
		return dockerclient.ContainerCreateOptions{}, fmt.Errorf("docker driver spec is required")
	}
	if ds.Image == "" {
		return dockerclient.ContainerCreateOptions{}, fmt.Errorf("docker image is required")
	}
	containerName := dockerContainerName(req.RuntimeName)

	tmpfs := make(map[string]string, len(ds.Tmpfs))
	for _, path := range ds.Tmpfs {
		tmpfs[path] = ""
	}

	resources, err := dockerResources(&ds.DriverDockerSpec)
	if err != nil {
		return dockerclient.ContainerCreateOptions{}, err
	}

	selected, err := selectDockerVolumes(r.cfg.Volumes, ds.Volumes)
	if err != nil {
		return dockerclient.ContainerCreateOptions{}, err
	}
	mounts, err := dockerMounts(req.WorkDir, selected)
	if err != nil {
		return dockerclient.ContainerCreateOptions{}, err
	}

	user := ds.User
	network := r.cfg.Network
	if ds.NetworkMode != "" {
		network = ds.NetworkMode
	}
	readOnly := ds.ReadOnly

	labels := map[string]string{
		dockerManagedLabel:   "true",
		dockerNotebookLabel:  req.Name,
		dockerProjectLabel:   req.ProjectID,
		dockerRuntimeLabel:   req.RuntimeName,
		dockerRuntimeIDLabel: r.runtimeID,
	}
	prepSteps := req.Spec.Spec.Prepare.RunSteps()
	// umask 0000: the work dir is bind-mounted 0777 (see Start) and what the
	// image user creates in it must stay writable by the server's uid, which
	// deletes the volume — Jupyter alone creates .ipynb_checkpoints on save.
	cmd := notebook.JupyterStartArgs(req.BaseURL, req.Token, notebook.ContainerWorkDir, 8888)
	entrypoint := []string(nil)
	if len(prepSteps) > 0 {
		script, err := notebook.BuildLaunchScript([]string{dockerNotebookUmask}, prepSteps, cmd, notebook.ContainerWorkDir)
		if err != nil {
			return dockerclient.ContainerCreateOptions{}, err
		}
		entrypoint = []string{"/bin/sh"}
		cmd = []string{"-lc", script}
	} else {
		cmd = append([]string{"/bin/sh", "-c", dockerNotebookUmask + ` && exec "$@"`, "sh"}, cmd...)
	}
	port := network_.MustParsePort(dockerNotebookPort)
	return dockerclient.ContainerCreateOptions{
		Name: containerName,
		Config: &container.Config{
			Entrypoint:   entrypoint,
			Image:        ds.Image,
			Cmd:          cmd,
			User:         user,
			WorkingDir:   notebook.ContainerWorkDir,
			Labels:       labels,
			Env:          req.ExtraEnv,
			ExposedPorts: network_.PortSet{port: struct{}{}},
		},
		HostConfig: &container.HostConfig{
			NetworkMode:    container.NetworkMode(network),
			PortBindings:   network_.PortMap{port: []network_.PortBinding{{HostIP: netip.MustParseAddr("127.0.0.1"), HostPort: strconv.Itoa(req.Port)}}},
			ReadonlyRootfs: readOnly,
			Tmpfs:          tmpfs,
			CapDrop:        []string{"ALL"},
			SecurityOpt:    []string{"no-new-privileges"},
			ShmSize:        resources.shmSize,
			Resources:      resources.resources,
			Mounts:         mounts,
		},
	}, nil
}

func (r *Driver) removeContainer(ctx context.Context, id string) error {
	_, err := r.client.ContainerRemove(ctx, id, dockerclient.ContainerRemoveOptions{Force: true})
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "is already in progress") || strings.Contains(msg, "No such container") {
		return nil
	}
	return err
}

func (r *Driver) listManagedContainers(ctx context.Context, name string) ([]container.Summary, error) {
	filters := dockerclient.Filters{}.Add("label", dockerManagedLabel+"=true")
	if name != "" {
		filters = filters.Add("label", dockerRuntimeLabel+"="+name)
	}
	filters = filters.Add("label", dockerRuntimeIDLabel+"="+r.runtimeID)
	list, err := r.client.ContainerList(ctx, dockerclient.ContainerListOptions{All: true, Filters: filters})
	if err != nil {
		return nil, fmt.Errorf("list notebook containers: %w", err)
	}
	return list.Items, nil
}

func (r *Driver) findManagedContainer(ctx context.Context, name string) ([]string, error) {
	items, err := r.listManagedContainers(ctx, name)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	return ids, nil
}

type dockerResourceSpec struct {
	resources container.Resources
	shmSize   int64
}

func dockerResources(ds *manifest.DriverDockerSpec) (dockerResourceSpec, error) {
	spec, err := dockerinfra.ResourcesFromDriverDocker(ds)
	if err != nil {
		return dockerResourceSpec{}, err
	}
	return dockerResourceSpec{resources: spec.Resources, shmSize: spec.ShmSize}, nil
}

func dockerMounts(workDir string, vols []Volume) ([]mount.Mount, error) {
	absWorkDir, err := filepath.Abs(workDir)
	if err != nil {
		return nil, fmt.Errorf("invalid work_dir: %w", err)
	}
	mounts := []mount.Mount{{
		Type:   mount.TypeBind,
		Source: absWorkDir,
		Target: notebook.ContainerWorkDir,
	}}
	targets := map[string]bool{notebook.ContainerWorkDir: true}
	for _, vol := range vols {
		if targets[vol.ContainerPath] {
			return nil, fmt.Errorf("duplicate docker volume container_path %q", vol.ContainerPath)
		}
		targets[vol.ContainerPath] = true
		mounts = append(mounts, mount.Mount{
			Type:     mount.TypeBind,
			Source:   vol.HostPath,
			Target:   vol.ContainerPath,
			ReadOnly: vol.ReadOnly,
		})
	}
	return mounts, nil
}

func selectDockerVolumes(allowlist []Volume, names []string) ([]Volume, error) {
	if len(names) == 0 {
		return nil, nil
	}
	byName := make(map[string]Volume, len(allowlist))
	for _, vol := range allowlist {
		byName[vol.Name] = vol
	}
	out := make([]Volume, 0, len(names))
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		vol, ok := byName[name]
		if !ok {
			return nil, fmt.Errorf("docker volume %q is not allowed", name)
		}
		out = append(out, vol)
	}
	return out, nil
}

func normalizeDockerConfig(cfg Config) (Config, error) {
	if cfg.Network == "" {
		cfg.Network = "bridge"
	}
	if cfg.Network != "bridge" && cfg.Network != "none" {
		return cfg, fmt.Errorf("runtime.docker.network must be bridge or none")
	}
	seenNames := map[string]bool{}
	seenTargets := map[string]bool{notebook.ContainerWorkDir: true}
	for i, vol := range cfg.Volumes {
		if vol.Name == "" {
			return cfg, fmt.Errorf("runtime.docker.volumes[%d].name is required", i)
		}
		if seenNames[vol.Name] {
			return cfg, fmt.Errorf("duplicate docker volume name %q", vol.Name)
		}
		seenNames[vol.Name] = true
		hostPath, err := secureHostPath(vol.HostPath)
		if err != nil {
			return cfg, fmt.Errorf("docker volume %q: %w", vol.Name, err)
		}
		if !filepath.IsAbs(vol.ContainerPath) {
			return cfg, fmt.Errorf("docker volume %q container_path must be absolute", vol.Name)
		}
		if vol.ContainerPath == notebook.ContainerWorkDir || strings.HasPrefix(vol.ContainerPath, notebook.ContainerWorkDir+"/") {
			return cfg, fmt.Errorf("docker volume %q overlaps notebook work dir", vol.Name)
		}
		if seenTargets[vol.ContainerPath] {
			return cfg, fmt.Errorf("duplicate docker volume container_path %q", vol.ContainerPath)
		}
		seenTargets[vol.ContainerPath] = true
		cfg.Volumes[i].HostPath = hostPath
		cfg.Volumes[i].ReadOnly = vol.ReadOnly
	}
	return cfg, nil
}

func secureHostPath(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("host_path is required")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve host_path: %w", err)
	}
	if resolved == "/" {
		return "", fmt.Errorf("host root cannot be mounted")
	}
	home, _ := os.UserHomeDir()
	if home != "" && resolved == home {
		return "", fmt.Errorf("user home cannot be mounted wholesale")
	}
	if resolved == "/var/run/docker.sock" || resolved == "/run/docker.sock" {
		return "", fmt.Errorf("docker socket cannot be mounted")
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("stat host_path: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("host_path must be a directory")
	}
	return resolved, nil
}

var dockerNamePattern = regexp.MustCompile(`[^a-zA-Z0-9_.-]+`)

func dockerContainerName(name string) string {
	clean := strings.Trim(dockerNamePattern.ReplaceAllString(name, "-"), "-_.")
	if clean == "" {
		clean = "notebook"
	}
	if len(clean) > 48 {
		clean = clean[:48]
	}
	return "piper-notebook-" + clean
}
