// Package docker implements the Docker-backed serving runtime.
// It uses the Docker API to deploy, stop, and observe model serving containers.
package docker

import (
	"context"
	"fmt"
	"log/slog"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	network_ "github.com/moby/moby/api/types/network"
	dockerclient "github.com/moby/moby/client"

	dockerinfra "github.com/loykin/piper/internal/docker"
	"github.com/loykin/piper/internal/manifest"
	iprocess "github.com/loykin/piper/internal/process"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/serving/servingdriver"
	"github.com/loykin/piper/internal/workloadlog"
)

const (
	dockerManagedLabel = "piper.managed"
	dockerServingLabel = "piper.serving"
	dockerProjectLabel = "piper.project-id"
	dockerRuntimeLabel = "piper.runtime-name"
)

// Config holds the Docker serving runtime configuration.
type Config struct {
	Network string // docker network name (default: "bridge")
}

type containerState struct {
	id     string
	stopCh chan struct{} // closed when Stop is called intentionally
}

// Driver manages serving containers via the Docker API.
type Driver struct {
	cfg        Config
	client     dockerinfra.API
	mu         sync.Mutex
	containers map[string]*containerState // runtimeName -> state
}

// New creates a Driver connected to the local Docker daemon.
func New(cfg Config) (*Driver, error) {
	if cfg.Network == "" {
		cfg.Network = "bridge"
	}
	cli, err := dockerinfra.NewClient()
	if err != nil {
		return nil, err
	}
	return NewWithClient(cfg, cli)
}

func NewWithClient(cfg Config, cli dockerinfra.API) (*Driver, error) {
	if cfg.Network == "" {
		cfg.Network = "bridge"
	}
	return &Driver{cfg: cfg, client: cli, containers: make(map[string]*containerState)}, nil
}

// ValidateSpec accepts a service placed on docker with a driver.docker.image.
func (d *Driver) ValidateSpec(spec manifest.DriverSpec) error {
	if err := manifest.ValidateRuntimePlacement(spec.Placement, manifest.RuntimeDocker); err != nil {
		return err
	}
	if spec.Docker == nil || spec.Docker.Image == "" {
		return fmt.Errorf("driver.docker.image is required")
	}
	return nil
}

// ModelDir is the read-only container mount of the host folder.
func (d *Driver) ModelDir(string) string { return servingdriver.ContainerModelDir }

// Deploy starts a serving container and attaches an exit watcher. The caller
// must not call Deploy again for the same RuntimeName while the first container
// is still running. Health checks are owned by the caller.
func (d *Driver) Deploy(ctx context.Context, req servingdriver.DeployRequest) (endpoint string, err error) {
	image := req.Image
	if image == "" {
		return "", fmt.Errorf("docker serving: image is required")
	}
	if req.Port == 0 {
		return "", fmt.Errorf("docker serving: port is required")
	}
	if len(req.Command) == 0 {
		return "", fmt.Errorf("docker serving: command is required")
	}

	// Remove any stale containers for this runtime name.
	if existing, listErr := d.findManagedContainers(ctx, req.RuntimeName); listErr == nil {
		for _, id := range existing {
			_, _ = d.client.ContainerStop(ctx, id, dockerclient.ContainerStopOptions{})
			_, _ = d.client.ContainerRemove(ctx, id, dockerclient.ContainerRemoveOptions{Force: true})
		}
	}

	envVars := make([]string, 0, len(req.Env))
	for k, v := range req.Env {
		envVars = append(envVars, k+"="+v)
	}

	portSpec := fmt.Sprintf("%d/tcp", req.Port)
	exposedPort := network_.MustParsePort(portSpec)
	labels := map[string]string{
		dockerManagedLabel: "true",
		dockerServingLabel: req.Name,
		dockerProjectLabel: req.ProjectID,
		dockerRuntimeLabel: req.RuntimeName,
	}
	resources, err := dockerinfra.ResourcesFromDriverDocker(req.Docker)
	if err != nil {
		return "", err
	}
	if req.GPUs != "" && len(resources.Resources.DeviceRequests) == 0 {
		gpuRequest, err := dockerinfra.GPUDeviceRequestFromSelector(req.GPUs)
		if err != nil {
			return "", err
		}
		resources.Resources.DeviceRequests = append(resources.Resources.DeviceRequests, gpuRequest)
	}
	var mounts []mount.Mount
	if req.ModelDir != "" {
		modelDir, absErr := filepath.Abs(req.ModelDir)
		if absErr != nil {
			return "", fmt.Errorf("docker serving: resolve model directory: %w", absErr)
		}
		mounts = append(mounts, mount.Mount{
			Type:     mount.TypeBind,
			Source:   modelDir,
			Target:   servingdriver.ContainerModelDir,
			ReadOnly: true,
		})
	}

	if err := dockerinfra.EnsureImage(ctx, d.client, image); err != nil {
		return "", err
	}
	// Past the pull a stop takes the container down instead of interrupting.
	ctx = context.WithoutCancel(ctx)
	// Expand $VAR / ${VAR} / $(VAR) against the container's own env, as the
	// baremetal supervisor and the k8s driver do, so one run.command works on
	// every runtime (PIPER_MODEL_DIR is the container mount path here).
	command := iprocess.ExpandArgs(req.Command, req.Env)
	created, createErr := d.client.ContainerCreate(ctx, dockerclient.ContainerCreateOptions{
		Name: containerName(req.RuntimeName),
		Config: &container.Config{
			Image:        image,
			Cmd:          command[1:],
			Entrypoint:   []string{command[0]},
			Env:          envVars,
			Labels:       labels,
			ExposedPorts: network_.PortSet{exposedPort: struct{}{}},
		},
		HostConfig: &container.HostConfig{
			NetworkMode: container.NetworkMode(d.cfg.Network),
			// Loopback only, like the notebook driver: the endpoint Piper
			// records and proxies is http://127.0.0.1:<port>. Docker's default
			// (no HostIP) publishes on every host interface, which exposes the
			// model to the network without Piper's authentication.
			PortBindings: network_.PortMap{exposedPort: []network_.PortBinding{{HostIP: netip.MustParseAddr("127.0.0.1"), HostPort: fmt.Sprintf("%d", req.Port)}}},
			Resources:    resources.Resources,
			ShmSize:      resources.ShmSize,
			Mounts:       mounts,
		},
	})
	if createErr != nil {
		return "", fmt.Errorf("docker serving: create container: %w", createErr)
	}

	if _, startErr := d.client.ContainerStart(ctx, created.ID, dockerclient.ContainerStartOptions{}); startErr != nil {
		_, _ = d.client.ContainerRemove(context.Background(), created.ID, dockerclient.ContainerRemoveOptions{Force: true})
		return "", fmt.Errorf("docker serving: start container: %w", startErr)
	}

	state := &containerState{id: created.ID, stopCh: make(chan struct{})}
	d.mu.Lock()
	d.containers[req.RuntimeName] = state
	d.mu.Unlock()

	endpoint = fmt.Sprintf("http://127.0.0.1:%d", req.Port)

	wait := d.client.ContainerWait(context.Background(), created.ID, dockerclient.ContainerWaitOptions{
		Condition: container.WaitConditionNotRunning,
	})
	go func() {
		status := serving.StatusStopped
		select {
		case waitErr := <-wait.Error:
			if waitErr != nil {
				select {
				case <-state.stopCh:
				default:
					status = serving.StatusFailed
				}
			}
		case result := <-wait.Result:
			select {
			case <-state.stopCh:
			default:
				if result.StatusCode != 0 {
					status = serving.StatusFailed
				}
			}
		}
		last := ""
		if status == serving.StatusFailed { // the log goes with the container
			last = dockerinfra.LastLine(context.Background(), d.client, created.ID)
		}
		_, _ = d.client.ContainerRemove(context.Background(), created.ID, dockerclient.ContainerRemoveOptions{Force: true})
		d.mu.Lock()
		if cs, ok := d.containers[req.RuntimeName]; ok && cs.id == created.ID {
			delete(d.containers, req.RuntimeName)
		}
		d.mu.Unlock()
		if req.OnExit != nil {
			req.OnExit(status, last)
		}
	}()

	slog.Info("docker serving container started", "name", req.Name, "container_id", created.ID, "endpoint", endpoint)
	return endpoint, nil
}

// Stop stops and removes the serving container for the given runtime name.
func (d *Driver) Stop(ctx context.Context, runtimeName string) error {
	d.mu.Lock()
	state, ok := d.containers[runtimeName]
	if ok {
		close(state.stopCh)
		delete(d.containers, runtimeName)
	}
	d.mu.Unlock()

	var id string
	if ok {
		id = state.id
	} else {
		ids, listErr := d.findManagedContainers(ctx, runtimeName)
		if listErr != nil {
			return listErr
		}
		if len(ids) == 0 {
			return nil
		}
		id = ids[0]
	}
	timeout := 10
	if _, err := d.client.ContainerStop(ctx, id, dockerclient.ContainerStopOptions{Timeout: &timeout}); err != nil {
		return fmt.Errorf("stop serving container: %w", err)
	}
	return nil
}

// Logs reads the log of the service's container.
func (d *Driver) Logs(ctx context.Context, runtimeName, cursor string, follow bool, emit func(workloadlog.Line) error) error {
	ids, err := d.findManagedContainers(ctx, runtimeName)
	if err != nil || len(ids) == 0 {
		return err
	}
	return dockerinfra.ReadLogs(ctx, d.client, ids[0], cursor, follow, emit)
}

// RemoveLog has nothing to do: the log is gone with the container.
func (d *Driver) RemoveLog(string) error { return nil }

// Recover scans for serving containers from a previous runtime instance and
// re-attaches exit watchers. Running containers call onRecovered; dead ones call onTerminal.
func (d *Driver) Recover(
	ctx context.Context,
	onRecovered func(servingdriver.RecoveredHandle) func(status string),
	onTerminal func(servingdriver.RecoveredHandle, string),
) error {
	items, err := d.listManagedContainers(ctx, "")
	if err != nil {
		return err
	}
	for _, item := range items {
		name := item.Labels[dockerServingLabel]
		rn := item.Labels[dockerRuntimeLabel]
		if name == "" || rn == "" {
			continue
		}
		rec := servingdriver.RecoveredHandle{
			ProjectID:   item.Labels[dockerProjectLabel],
			Name:        name,
			RuntimeName: rn,
			Port:        dockerHostPort(item, 0),
		}
		id := item.ID
		if item.State == container.StateRunning || item.State == container.StateRestarting {
			state := &containerState{id: id, stopCh: make(chan struct{})}
			d.mu.Lock()
			d.containers[rn] = state
			d.mu.Unlock()
			onExit := onRecovered(rec)
			wait := d.client.ContainerWait(context.Background(), id, dockerclient.ContainerWaitOptions{
				Condition: container.WaitConditionNotRunning,
			})
			go func(rn, containerID string, state *containerState) {
				status := serving.StatusStopped
				select {
				case waitErr := <-wait.Error:
					if waitErr != nil {
						select {
						case <-state.stopCh:
						default:
							status = serving.StatusFailed
						}
					}
				case result := <-wait.Result:
					select {
					case <-state.stopCh:
					default:
						if result.StatusCode != 0 {
							status = serving.StatusFailed
						}
					}
				}
				_, _ = d.client.ContainerRemove(context.Background(), containerID, dockerclient.ContainerRemoveOptions{Force: true})
				d.mu.Lock()
				if cs, ok := d.containers[rn]; ok && cs.id == containerID {
					delete(d.containers, rn)
				}
				d.mu.Unlock()
				onExit(status)
			}(rn, id, state)
		} else {
			status := serving.StatusStopped
			if result, inspectErr := d.client.ContainerInspect(ctx, id, dockerclient.ContainerInspectOptions{}); inspectErr == nil {
				if result.Container.State != nil && result.Container.State.ExitCode != 0 {
					status = serving.StatusFailed
				}
			}
			_, _ = d.client.ContainerRemove(ctx, id, dockerclient.ContainerRemoveOptions{Force: true})
			onTerminal(rec, status)
		}
	}
	return nil
}

func (d *Driver) listManagedContainers(ctx context.Context, runtimeName string) ([]container.Summary, error) {
	filters := dockerclient.Filters{}.Add("label", dockerManagedLabel+"=true", dockerServingLabel)
	if runtimeName != "" {
		filters = filters.Add("label", dockerRuntimeLabel+"="+runtimeName)
	}
	list, err := d.client.ContainerList(ctx, dockerclient.ContainerListOptions{All: true, Filters: filters})
	if err != nil {
		return nil, fmt.Errorf("list serving containers: %w", err)
	}
	return list.Items, nil
}

func (d *Driver) findManagedContainers(ctx context.Context, runtimeName string) ([]string, error) {
	items, err := d.listManagedContainers(ctx, runtimeName)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	return ids, nil
}

func dockerHostPort(item container.Summary, privatePort uint16) int {
	for _, port := range item.Ports {
		if (privatePort == 0 || port.PrivatePort == privatePort) && port.Type == "tcp" {
			return int(port.PublicPort)
		}
	}
	return 0
}

func containerName(rn string) string {
	clean := strings.NewReplacer(":", "-", "/", "-", "__", "-").Replace(rn)
	if len(clean) > 48 {
		clean = clean[:48]
	}
	return "piper-serving-" + clean
}
