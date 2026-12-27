package docker

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	dockerclient "github.com/moby/moby/client"

	dockerinfra "github.com/loykin/piper/internal/docker"
	"github.com/loykin/piper/internal/docker/dockertest"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/serving"
	servingdriver "github.com/loykin/piper/internal/serving/servingdriver"
	"github.com/loykin/piper/internal/serving/servingdriver/drivertest"
)

func TestDockerDriverContract(t *testing.T) {
	drivertest.RunContract(t, func() servingdriver.Driver {
		d, err := NewWithClient(Config{}, &recoveryClient{})
		if err != nil {
			t.Fatalf("NewWithClient: %v", err)
		}
		return d
	})
}

func TestDockerRecoverableContract(t *testing.T) {
	drivertest.RunRecoverableContract(t, func() interface {
		servingdriver.Driver
		servingdriver.Recoverable
	} {
		d, err := NewWithClient(Config{}, &recoveryClient{})
		if err != nil {
			t.Fatalf("NewWithClient: %v", err)
		}
		return d
	})
}

var _ servingdriver.Driver = (*Driver)(nil)
var _ servingdriver.Recoverable = (*Driver)(nil)

type recoveryClient struct {
	dockerinfra.API
	items []container.Summary
}

func (c *recoveryClient) ContainerList(context.Context, dockerclient.ContainerListOptions) (dockerclient.ContainerListResult, error) {
	return dockerclient.ContainerListResult{Items: c.items}, nil
}
func (c *recoveryClient) ContainerInspect(context.Context, string, dockerclient.ContainerInspectOptions) (dockerclient.ContainerInspectResult, error) {
	return dockerclient.ContainerInspectResult{Container: container.InspectResponse{State: &container.State{ExitCode: 0}}}, nil
}
func (c *recoveryClient) ContainerRemove(context.Context, string, dockerclient.ContainerRemoveOptions) (dockerclient.ContainerRemoveResult, error) {
	return dockerclient.ContainerRemoveResult{}, nil
}

func TestRecoverReportsTerminalContainer(t *testing.T) {
	cli := &recoveryClient{items: []container.Summary{{
		ID: "container-1", State: container.StateExited,
		Labels: map[string]string{
			dockerManagedLabel: "true", dockerServingLabel: "demo", dockerProjectLabel: "project-a",
			dockerRuntimeLabel: "project-a__demo",
		},
	}}}
	d, err := NewWithClient(Config{}, cli)
	if err != nil {
		t.Fatal(err)
	}
	var recovered bool
	var terminal servingdriver.RecoveredHandle
	var status string
	if err := d.Recover(context.Background(), func(servingdriver.RecoveredHandle) func(string) {
		recovered = true
		return func(string) {}
	}, func(handle servingdriver.RecoveredHandle, got string) {
		terminal, status = handle, got
	}); err != nil {
		t.Fatal(err)
	}
	if recovered {
		t.Fatal("terminal container was reported as recovered")
	}
	if terminal.RuntimeName != "project-a__demo" || status != serving.StatusStopped {
		t.Fatalf("terminal = %#v, status = %q", terminal, status)
	}
}

// A serving image the daemon has never seen is pulled before the container is
// created, as kubelet does for the k8s runtime.
func TestDeployPullsMissingImage(t *testing.T) {
	cli := &deployClient{images: dockertest.Images{Missing: map[string]bool{"model:test": true}}}
	d, err := NewWithClient(Config{}, cli)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Deploy(context.Background(), servingdriver.DeployRequest{
		ProjectID: "project-a", Name: "demo", RuntimeName: "project-a__demo",
		Image: "model:test", Command: []string{"serve"}, Port: 18080,
	}); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if got := cli.images.PulledImages(); len(got) != 1 || got[0] != "model:test" {
		t.Fatalf("pulled = %v, want [model:test]", got)
	}
}

func TestDeployAppliesDockerResourcesAndGPUs(t *testing.T) {
	cli := &deployClient{}
	d, err := NewWithClient(Config{}, cli)
	if err != nil {
		t.Fatal(err)
	}
	_, err = d.Deploy(context.Background(), servingdriver.DeployRequest{
		ProjectID:   "project-a",
		Name:        "demo",
		RuntimeName: "project-a__demo",
		Image:       "model:test",
		Command:     []string{"serve"},
		Port:        18080,
		Docker: &manifest.DriverDockerSpec{
			CPUs:     "1.5",
			MemLimit: "512m",
			Deploy: &manifest.DockerDeploySpec{Resources: manifest.DockerDeployResources{
				Reservations: &manifest.DockerReservations{Devices: []manifest.DockerDevice{{
					DeviceIDs:    []string{"0", "1"},
					Capabilities: []string{"gpu"},
				}}},
			}},
		},
	})
	if err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	host := cli.create.HostConfig
	if host.Resources.NanoCPUs != 1_500_000_000 {
		t.Fatalf("NanoCPUs = %d", host.Resources.NanoCPUs)
	}
	if host.Resources.Memory != 512*1024*1024 {
		t.Fatalf("Memory = %d", host.Resources.Memory)
	}
	if len(host.Resources.DeviceRequests) != 1 {
		t.Fatalf("DeviceRequests = %#v", host.Resources.DeviceRequests)
	}
	if got := host.Resources.DeviceRequests[0].DeviceIDs; len(got) != 2 || got[0] != "0" || got[1] != "1" {
		t.Fatalf("DeviceIDs = %#v", got)
	}
}

func TestDeployAppliesProcessGPUSelectorWhenDockerHasNoDeviceRequests(t *testing.T) {
	cli := &deployClient{}
	d, err := NewWithClient(Config{}, cli)
	if err != nil {
		t.Fatal(err)
	}
	_, err = d.Deploy(context.Background(), servingdriver.DeployRequest{
		ProjectID:   "project-a",
		Name:        "demo",
		RuntimeName: "project-a__demo",
		Image:       "model:test",
		Command:     []string{"serve"},
		Port:        18080,
		GPUs:        "all",
	})
	if err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if len(cli.create.HostConfig.Resources.DeviceRequests) != 1 || cli.create.HostConfig.Resources.DeviceRequests[0].Count != -1 {
		t.Fatalf("DeviceRequests = %#v", cli.create.HostConfig.Resources.DeviceRequests)
	}
}

func TestDeployMountsModelDirectoryReadOnly(t *testing.T) {
	cli := &deployClient{}
	d, err := NewWithClient(Config{}, cli)
	if err != nil {
		t.Fatal(err)
	}
	modelDir := t.TempDir()
	_, err = d.Deploy(context.Background(), servingdriver.DeployRequest{
		ProjectID: "project-a", Name: "demo", RuntimeName: "project-a__demo",
		Image: "model:test", Command: []string{"serve"}, Port: 18080,
		ModelDir: modelDir,
		Env:      map[string]string{"PIPER_MODEL_DIR": servingdriver.ContainerModelDir},
	})
	if err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	mounts := cli.create.HostConfig.Mounts
	if len(mounts) != 1 {
		t.Fatalf("mounts = %#v", mounts)
	}
	wantSource, _ := filepath.Abs(modelDir)
	if mounts[0].Source != wantSource || mounts[0].Target != servingdriver.ContainerModelDir || !mounts[0].ReadOnly {
		t.Fatalf("model mount = %#v", mounts[0])
	}
}

// run.command placeholders are expanded against the container env, so
// $PIPER_MODEL_DIR resolves to the container mount path, matching the
// baremetal supervisor and the k8s driver.
func TestDeployExpandsCommandPlaceholders(t *testing.T) {
	cli := &deployClient{}
	d, err := NewWithClient(Config{}, cli)
	if err != nil {
		t.Fatal(err)
	}
	_, err = d.Deploy(context.Background(), servingdriver.DeployRequest{
		ProjectID: "project-a", Name: "demo", RuntimeName: "project-a__demo",
		Image:   "model:test",
		Command: []string{"$PIPER_MODEL_DIR/serve", "--model", "${PIPER_MODEL_DIR}", "--name", "$(PIPER_SERVICE_NAME)"},
		Port:    18080,
		Env: map[string]string{
			"PIPER_MODEL_DIR":    servingdriver.ContainerModelDir,
			"PIPER_SERVICE_NAME": "demo",
		},
	})
	if err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	cfg := cli.create.Config
	wantEntry := servingdriver.ContainerModelDir + "/serve"
	if len(cfg.Entrypoint) != 1 || cfg.Entrypoint[0] != wantEntry {
		t.Fatalf("Entrypoint = %#v, want [%q]", cfg.Entrypoint, wantEntry)
	}
	wantCmd := []string{"--model", servingdriver.ContainerModelDir, "--name", "demo"}
	if len(cfg.Cmd) != len(wantCmd) {
		t.Fatalf("Cmd = %#v, want %#v", cfg.Cmd, wantCmd)
	}
	for i := range wantCmd {
		if cfg.Cmd[i] != wantCmd[i] {
			t.Fatalf("Cmd = %#v, want %#v", cfg.Cmd, wantCmd)
		}
	}
}

type deployClient struct {
	dockerinfra.API
	images dockertest.Images
	create dockerclient.ContainerCreateOptions
}

func (c *deployClient) ContainerList(context.Context, dockerclient.ContainerListOptions) (dockerclient.ContainerListResult, error) {
	return dockerclient.ContainerListResult{}, nil
}

func (c *deployClient) ContainerCreate(_ context.Context, opts dockerclient.ContainerCreateOptions) (dockerclient.ContainerCreateResult, error) {
	if err := c.images.CheckCreate(opts.Config.Image); err != nil {
		return dockerclient.ContainerCreateResult{}, err
	}
	c.create = opts
	return dockerclient.ContainerCreateResult{ID: "container-123456789"}, nil
}

func (c *deployClient) ContainerStart(context.Context, string, dockerclient.ContainerStartOptions) (dockerclient.ContainerStartResult, error) {
	return dockerclient.ContainerStartResult{}, nil
}

func (c *deployClient) ContainerWait(context.Context, string, dockerclient.ContainerWaitOptions) dockerclient.ContainerWaitResult {
	return dockerclient.ContainerWaitResult{
		Result: make(chan container.WaitResponse),
		Error:  make(chan error),
	}
}

func (c *deployClient) ImageInspect(ctx context.Context, image string, opts ...dockerclient.ImageInspectOption) (dockerclient.ImageInspectResult, error) {
	return c.images.ImageInspect(ctx, image, opts...)
}

func (c *deployClient) ImagePull(ctx context.Context, image string, opts dockerclient.ImagePullOptions) (dockerclient.ImagePullResponse, error) {
	return c.images.ImagePull(ctx, image, opts)
}

// Docker needs driver.docker.image, also with an empty placement, and serves
// the model at the read-only container mount.
func TestValidateSpecAndModelDir(t *testing.T) {
	d, err := NewWithClient(Config{}, &recoveryClient{})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.ValidateSpec(manifest.DriverSpec{}); err == nil {
		t.Fatal("spec without an image accepted")
	}
	image := &manifest.DriverDockerSpec{Image: "server:test"}
	if err := d.ValidateSpec(manifest.DriverSpec{Docker: image}); err != nil {
		t.Fatal(err)
	}
	if err := d.ValidateSpec(manifest.DriverSpec{Placement: manifest.PlacementSpec{Runtime: "k8s"}, Docker: image}); err == nil {
		t.Fatal("k8s placement accepted")
	}
	if got := d.ModelDir("/host/model"); got != servingdriver.ContainerModelDir {
		t.Fatalf("ModelDir = %q, want %q", got, servingdriver.ContainerModelDir)
	}
}

// exitedClient has a container that failed, until it is removed.
type exitedClient struct {
	deployClient
	mu      sync.Mutex
	removed bool
}

func (c *exitedClient) ContainerWait(context.Context, string, dockerclient.ContainerWaitOptions) dockerclient.ContainerWaitResult {
	result := make(chan container.WaitResponse, 1)
	result <- container.WaitResponse{StatusCode: 1}
	return dockerclient.ContainerWaitResult{Result: result, Error: make(chan error)}
}

func (c *exitedClient) ContainerRemove(context.Context, string, dockerclient.ContainerRemoveOptions) (dockerclient.ContainerRemoveResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.removed = true
	return dockerclient.ContainerRemoveResult{}, nil
}

func (c *exitedClient) ContainerLogs(context.Context, string, dockerclient.ContainerLogsOptions) (dockerclient.ContainerLogsResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.removed {
		return nil, cerrdefs.ErrNotFound
	}
	text := "2026-12-27T00:00:01Z no such module\n"
	return io.NopCloser(strings.NewReader(string([]byte{byte(stdcopy.Stderr), 0, 0, 0, 0, 0, 0, byte(len(text))}) + text)), nil
}

// The log goes with the container, so the last line is read before it does.
func TestExitHandsOverTheLastLine(t *testing.T) {
	d, err := NewWithClient(Config{}, &exitedClient{})
	if err != nil {
		t.Fatal(err)
	}
	exits := make(chan [2]string, 1)
	if _, err := d.Deploy(t.Context(), servingdriver.DeployRequest{
		ProjectID: "project-a", Name: "demo", RuntimeName: "project-a__demo",
		Image: "model:test", Command: []string{"serve"}, Port: 18080,
		OnExit: func(status, lastLine string) { exits <- [2]string{status, lastLine} },
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-exits:
		if got != [2]string{serving.StatusFailed, "no such module"} {
			t.Fatalf("exit = %q", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no exit")
	}
}
