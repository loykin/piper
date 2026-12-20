package docker

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	dockerclient "github.com/moby/moby/client"

	dockerinfra "github.com/loykin/piper/internal/docker"
	"github.com/loykin/piper/internal/docker/dockertest"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/notebookdriver"
	"github.com/loykin/piper/internal/notebook/notebookdriver/drivertest"
)

var _ notebookdriver.Driver = (*Driver)(nil)
var _ notebookdriver.Recoverable = (*Driver)(nil)

func TestDockerDriverContract(t *testing.T) {
	drivertest.RunContract(t, func() notebookdriver.Driver {
		d, err := NewWithClient(Config{}, "worker-test", &fakeDockerClient{})
		if err != nil {
			t.Fatalf("NewWithClient: %v", err)
		}
		return d
	})
}

func TestDockerRecoverableContract(t *testing.T) {
	drivertest.RunRecoverableContract(t, func() interface {
		notebookdriver.Driver
		notebookdriver.Recoverable
	} {
		d, err := NewWithClient(Config{}, "worker-test", &fakeDockerClient{})
		if err != nil {
			t.Fatalf("NewWithClient: %v", err)
		}
		return d
	})
}

func TestDockerRuntimeContainerCreateOptions(t *testing.T) {
	root := t.TempDir()
	datasets := filepath.Join(root, "datasets")
	if err := os.Mkdir(datasets, 0755); err != nil {
		t.Fatal(err)
	}
	rt, err := NewWithClient(Config{
		Network: "bridge",
		Volumes: []Volume{{
			Name:          "datasets",
			HostPath:      datasets,
			ContainerPath: "/mnt/datasets",
			ReadOnly:      true,
		}},
	}, "test-agent", &fakeDockerClient{})
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	var spec notebook.Notebook
	spec.Metadata.Name = "analysis"
	spec.Spec.Driver.Docker = &manifest.NotebookDockerSpec{
		DriverDockerSpec: manifest.DriverDockerSpec{
			Image:    "jupyter/scipy-notebook:latest",
			CPUs:     "2",
			MemLimit: "4g",
			ShmSize:  "1g",
			Deploy: &manifest.DockerDeploySpec{
				Resources: manifest.DockerDeployResources{
					Reservations: &manifest.DockerReservations{
						Devices: []manifest.DockerDevice{{
							Driver:       "nvidia",
							DeviceIDs:    []string{"0", "1"},
							Capabilities: []string{"gpu"},
						}},
					},
				},
			},
		},
		Volumes: []string{"datasets"},
	}

	opts, err := rt.containerCreateOptions(notebookdriver.StartRequest{
		RuntimeName: "analysis",
		Name:        "analysis",
		Spec:        spec,
		WorkDir:     t.TempDir(),
		Port:        18888,
		Token:       "",
		BaseURL:     "/notebooks/analysis/proxy/",
	})
	if err != nil {
		t.Fatalf("container options: %v", err)
	}
	if opts.Config.Image != "jupyter/scipy-notebook:latest" {
		t.Fatalf("image = %q", opts.Config.Image)
	}
	if opts.Name != "piper-notebook-analysis" {
		t.Fatalf("name = %q", opts.Name)
	}
	if opts.Config.Labels[dockerNotebookLabel] != "analysis" || opts.Config.Labels[dockerRuntimeLabel] != "analysis" {
		t.Fatalf("identity labels = %#v", opts.Config.Labels)
	}
	if got := opts.HostConfig.PortBindings[network.MustParsePort("8888/tcp")][0].HostPort; got != "18888" {
		t.Fatalf("host port = %q", got)
	}
	if opts.HostConfig.Resources.NanoCPUs != 2_000_000_000 {
		t.Fatalf("NanoCPUs = %d", opts.HostConfig.Resources.NanoCPUs)
	}
	if len(opts.HostConfig.Resources.DeviceRequests) != 1 {
		t.Fatalf("DeviceRequests = %#v", opts.HostConfig.Resources.DeviceRequests)
	}
	if len(opts.HostConfig.Mounts) != 2 {
		t.Fatalf("mounts = %#v", opts.HostConfig.Mounts)
	}
	if !opts.HostConfig.Mounts[1].ReadOnly {
		t.Fatal("datasets mount should be read-only")
	}
	wantArgs := append([]string{"/bin/sh", "-c", `umask 0000 && exec "$@"`, "sh"},
		notebook.JupyterStartArgs("/notebooks/analysis/proxy/", "", notebook.ContainerWorkDir, 8888)...)
	if len(opts.Config.Cmd) != len(wantArgs) {
		t.Fatalf("cmd = %#v, want %#v", opts.Config.Cmd, wantArgs)
	}
	for i, want := range wantArgs {
		if opts.Config.Cmd[i] != want {
			t.Fatalf("cmd[%d] = %q, want %q", i, opts.Config.Cmd[i], want)
		}
	}
}

func TestDockerRuntimeRejectsUnallowedVolume(t *testing.T) {
	rt, err := NewWithClient(Config{}, "test-agent", &fakeDockerClient{})
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	var spec notebook.Notebook
	spec.Metadata.Name = "analysis"
	spec.Spec.Driver.Docker = &manifest.NotebookDockerSpec{
		Volumes: []string{"host-root"},
	}

	if _, err := rt.containerCreateOptions(notebookdriver.StartRequest{
		RuntimeName: "analysis",
		Name:        "analysis",
		Spec:        spec,
		WorkDir:     t.TempDir(),
		Port:        18888,
		Token:       "",
		BaseURL:     "/notebooks/analysis/proxy/",
	}); err == nil {
		t.Fatal("expected unallowed volume error")
	}
}

func TestDockerRuntimePrepWrapsLaunchCommand(t *testing.T) {
	rt, err := NewWithClient(Config{}, "test-agent", &fakeDockerClient{})
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	var spec notebook.Notebook
	spec.Metadata.Name = "analysis"
	spec.Spec.Driver.Docker = &manifest.NotebookDockerSpec{DriverDockerSpec: manifest.DriverDockerSpec{Image: "jupyter/scipy-notebook:latest"}}
	spec.Spec.Prepare = &notebook.NotebookPrepareSpec{
		Steps: []notebook.NotebookPrepareStep{
			{Type: notebook.PrepareStepCommand, Command: []string{"bash", "-lc", "echo docker prep"}},
		},
	}

	opts, err := rt.containerCreateOptions(notebookdriver.StartRequest{
		RuntimeName: "analysis",
		Name:        "analysis",
		Spec:        spec,
		WorkDir:     t.TempDir(),
		Port:        18888,
		Token:       "",
		BaseURL:     "/notebooks/analysis/proxy/",
	})
	if err != nil {
		t.Fatalf("container options: %v", err)
	}
	if len(opts.Config.Entrypoint) != 1 || opts.Config.Entrypoint[0] != "/bin/sh" {
		t.Fatalf("entrypoint = %#v", opts.Config.Entrypoint)
	}
	if len(opts.Config.Cmd) != 2 || opts.Config.Cmd[0] != "-lc" {
		t.Fatalf("cmd = %#v", opts.Config.Cmd)
	}
	if !strings.Contains(opts.Config.Cmd[1], "umask 0000\n") {
		t.Fatalf("wrapped script = %q, want umask 0000", opts.Config.Cmd[1])
	}
	if !strings.Contains(opts.Config.Cmd[1], "echo docker prep") {
		t.Fatalf("wrapped script = %q", opts.Config.Cmd[1])
	}
}

func TestDockerContainerNameSanitization(t *testing.T) {
	got := dockerContainerName("Team A/Notebook@2026")
	if got != "piper-notebook-Team-A-Notebook-2026" {
		t.Fatalf("container name = %q", got)
	}
}

func TestNewDockerClientUsesDockerDesktopSocketWhenPresent(t *testing.T) {
	if os.Getenv("DOCKER_HOST") != "" {
		t.Skip("DOCKER_HOST is set")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(home, ".docker", "run", "docker.sock")
	if info, err := os.Stat(socket); err != nil || info.IsDir() {
		t.Skip("Docker Desktop socket not present")
	}
	cli, err := dockerinfra.NewClient()
	if err != nil {
		t.Fatalf("newDockerClient: %v", err)
	}
	if got, want := cli.DaemonHost(), "unix://"+socket; got != want {
		t.Fatalf("daemon host = %q, want %q", got, want)
	}
}

func TestDockerGPUResources(t *testing.T) {
	allDS := &manifest.DriverDockerSpec{
		Deploy: &manifest.DockerDeploySpec{
			Resources: manifest.DockerDeployResources{
				Reservations: &manifest.DockerReservations{
					Devices: []manifest.DockerDevice{{
						Driver:       "nvidia",
						Count:        "all",
						Capabilities: []string{"gpu"},
					}},
				},
			},
		},
	}
	all, err := dockerResources(allDS)
	if err != nil {
		t.Fatal(err)
	}
	if all.resources.DeviceRequests[0].Count != -1 {
		t.Fatalf("all GPU count = %d", all.resources.DeviceRequests[0].Count)
	}

	selectedDS := &manifest.DriverDockerSpec{
		Deploy: &manifest.DockerDeploySpec{
			Resources: manifest.DockerDeployResources{
				Reservations: &manifest.DockerReservations{
					Devices: []manifest.DockerDevice{{
						Driver:       "nvidia",
						DeviceIDs:    []string{"0", "1"},
						Capabilities: []string{"gpu"},
					}},
				},
			},
		},
	}
	selected, err := dockerResources(selectedDS)
	if err != nil {
		t.Fatal(err)
	}
	if got := selected.resources.DeviceRequests[0].DeviceIDs; len(got) != 2 || got[0] != "0" || got[1] != "1" {
		t.Fatalf("GPU ids = %#v", got)
	}
}

func TestDockerRecoverRegistersBeforeWatching(t *testing.T) {
	cli := &recoveryDockerClient{
		items: []container.Summary{{
			ID:    "running-id",
			State: container.StateRunning,
			Labels: map[string]string{
				dockerManagedLabel:   "true",
				dockerNotebookLabel:  "demo",
				dockerProjectLabel:   "project-a",
				dockerRuntimeLabel:   "project-a__demo",
				dockerRuntimeIDLabel: "worker-1",
			},
			Ports: []container.PortSummary{{PrivatePort: 8888, PublicPort: 18888, Type: "tcp"}},
		}},
	}
	rt, err := NewWithClient(Config{}, "worker-1", cli)
	if err != nil {
		t.Fatal(err)
	}

	registered := false
	cli.onWait = func() {
		if !registered {
			t.Error("ContainerWait attached before worker registration")
		}
	}
	if err := rt.Recover(context.Background(), func(rec notebookdriver.RecoveredHandle) func(string) {
		registered = true
		if rec.ProjectID != "project-a" || rec.Name != "demo" || rec.RuntimeName != "project-a__demo" || rec.Port != 18888 {
			t.Fatalf("recovered = %#v", rec)
		}
		return func(string) {}
	}, func(notebookdriver.RecoveredHandle, string) {}); err != nil {
		t.Fatal(err)
	}
}

func TestDockerRecoverOnlyUsesCurrentWorkerContainers(t *testing.T) {
	cli := &recoveryDockerClient{
		items: []container.Summary{
			{ID: "other", State: container.StateRunning, Labels: map[string]string{
				dockerManagedLabel: "true", dockerNotebookLabel: "other", dockerRuntimeLabel: "project-b__other", dockerRuntimeIDLabel: "worker-2",
			}},
		},
	}
	rt, err := NewWithClient(Config{}, "worker-1", cli)
	if err != nil {
		t.Fatal(err)
	}

	var exits []string
	if err := rt.Recover(context.Background(), func(notebookdriver.RecoveredHandle) func(string) {
		t.Fatal("another worker's container should not be recovered")
		return func(string) {}
	}, func(rec notebookdriver.RecoveredHandle, status string) {
		exits = append(exits, rec.Name+":"+status)
	}); err != nil {
		t.Fatal(err)
	}
	if len(exits) != 0 {
		t.Fatalf("exits = %v", exits)
	}
	if len(cli.removed) != 0 {
		t.Fatalf("removed = %v", cli.removed)
	}
}

// A fresh docker installation has none of the images a notebook names; the
// driver pulls a missing image, as kubelet does for the k8s runtime.
func TestDockerStartPullsMissingImage(t *testing.T) {
	const image = "quay.io/jupyter/minimal-notebook:latest"
	cli := &fakeDockerClient{Images: dockertest.Images{Missing: map[string]bool{image: true}}}
	d, err := NewWithClient(Config{}, "worker-test", cli)
	if err != nil {
		t.Fatal(err)
	}
	spec := notebook.Notebook{}
	spec.Spec.Driver.Docker = &manifest.NotebookDockerSpec{DriverDockerSpec: manifest.DriverDockerSpec{Image: image}}
	if _, err := d.Start(context.Background(), notebookdriver.StartRequest{
		RuntimeName: "p__nb", ProjectID: "p", Name: "nb", Spec: spec, WorkDir: t.TempDir(), Port: 18999,
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got := cli.PulledImages(); len(got) != 1 || got[0] != image {
		t.Fatalf("pulled = %v, want [%s]", got, image)
	}
}

func TestDockerRuntimeRequiresRuntimeID(t *testing.T) {
	if _, err := NewWithClient(Config{}, "", &fakeDockerClient{}); err == nil {
		t.Fatal("expected empty worker ID to be rejected")
	}
}

type fakeDockerClient struct{ dockertest.Images }

func (f *fakeDockerClient) ContainerCreate(_ context.Context, opts dockerclient.ContainerCreateOptions) (dockerclient.ContainerCreateResult, error) {
	if err := f.CheckCreate(opts.Config.Image); err != nil {
		return dockerclient.ContainerCreateResult{}, err
	}
	return dockerclient.ContainerCreateResult{ID: "container-id"}, nil
}

func (f *fakeDockerClient) ContainerInspect(context.Context, string, dockerclient.ContainerInspectOptions) (dockerclient.ContainerInspectResult, error) {
	return dockerclient.ContainerInspectResult{}, nil
}

func (f *fakeDockerClient) ContainerStart(context.Context, string, dockerclient.ContainerStartOptions) (dockerclient.ContainerStartResult, error) {
	return dockerclient.ContainerStartResult{}, nil
}

func (f *fakeDockerClient) ContainerStop(context.Context, string, dockerclient.ContainerStopOptions) (dockerclient.ContainerStopResult, error) {
	return dockerclient.ContainerStopResult{}, nil
}

func (f *fakeDockerClient) ContainerRemove(context.Context, string, dockerclient.ContainerRemoveOptions) (dockerclient.ContainerRemoveResult, error) {
	return dockerclient.ContainerRemoveResult{}, nil
}

func (f *fakeDockerClient) ContainerList(context.Context, dockerclient.ContainerListOptions) (dockerclient.ContainerListResult, error) {
	return dockerclient.ContainerListResult{}, nil
}

func (f *fakeDockerClient) ContainerLogs(context.Context, string, dockerclient.ContainerLogsOptions) (dockerclient.ContainerLogsResult, error) {
	return io.NopCloser(strings.NewReader("")), nil
}

func (f *fakeDockerClient) ContainerWait(context.Context, string, dockerclient.ContainerWaitOptions) dockerclient.ContainerWaitResult {
	result := make(chan container.WaitResponse, 1)
	errs := make(chan error, 1)
	result <- container.WaitResponse{StatusCode: 0}
	return dockerclient.ContainerWaitResult{Result: result, Error: errs}
}

type recoveryDockerClient struct {
	dockertest.Images
	mu      sync.Mutex
	items   []container.Summary
	removed []string
	onWait  func()
}

func (f *recoveryDockerClient) ContainerCreate(context.Context, dockerclient.ContainerCreateOptions) (dockerclient.ContainerCreateResult, error) {
	return dockerclient.ContainerCreateResult{}, nil
}
func (f *recoveryDockerClient) ContainerInspect(context.Context, string, dockerclient.ContainerInspectOptions) (dockerclient.ContainerInspectResult, error) {
	return dockerclient.ContainerInspectResult{Container: container.InspectResponse{State: &container.State{ExitCode: 0}}}, nil
}
func (f *recoveryDockerClient) ContainerStart(context.Context, string, dockerclient.ContainerStartOptions) (dockerclient.ContainerStartResult, error) {
	return dockerclient.ContainerStartResult{}, nil
}
func (f *recoveryDockerClient) ContainerStop(context.Context, string, dockerclient.ContainerStopOptions) (dockerclient.ContainerStopResult, error) {
	return dockerclient.ContainerStopResult{}, nil
}
func (f *recoveryDockerClient) ContainerRemove(_ context.Context, id string, _ dockerclient.ContainerRemoveOptions) (dockerclient.ContainerRemoveResult, error) {
	f.mu.Lock()
	f.removed = append(f.removed, id)
	f.mu.Unlock()
	return dockerclient.ContainerRemoveResult{}, nil
}
func (f *recoveryDockerClient) ContainerList(context.Context, dockerclient.ContainerListOptions) (dockerclient.ContainerListResult, error) {
	return dockerclient.ContainerListResult{Items: f.items}, nil
}
func (f *recoveryDockerClient) ContainerLogs(context.Context, string, dockerclient.ContainerLogsOptions) (dockerclient.ContainerLogsResult, error) {
	return io.NopCloser(strings.NewReader("")), nil
}

func (f *recoveryDockerClient) ContainerWait(context.Context, string, dockerclient.ContainerWaitOptions) dockerclient.ContainerWaitResult {
	if f.onWait != nil {
		f.onWait()
	}
	return dockerclient.ContainerWaitResult{
		Result: make(chan container.WaitResponse),
		Error:  make(chan error),
	}
}

// goneContainerClient lists a container that its exit watcher removes before
// Stop reaches it, as on Manager.Delete's second Stop.
type goneContainerClient struct{ fakeDockerClient }

func (f *goneContainerClient) ContainerList(context.Context, dockerclient.ContainerListOptions) (dockerclient.ContainerListResult, error) {
	return dockerclient.ContainerListResult{Items: []container.Summary{{ID: "gone-container"}}}, nil
}

func (f *goneContainerClient) ContainerStop(_ context.Context, id string, _ dockerclient.ContainerStopOptions) (dockerclient.ContainerStopResult, error) {
	return dockerclient.ContainerStopResult{}, errors.New("Error response from daemon: No such container: " + id)
}

func TestDockerRuntimeStopTreatsRemovedContainerAsStopped(t *testing.T) {
	rt, err := NewWithClient(Config{Network: "bridge"}, "worker-1", &goneContainerClient{})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Stop(context.Background(), "p__nb"); err != nil {
		t.Fatalf("Stop of an already removed container = %v, want nil", err)
	}
}

// The docker backend needs driver.docker.image, also with an empty
// placement; another runtime's placement is rejected.
func TestValidateSpecRequiresDockerImage(t *testing.T) {
	d, err := NewWithClient(Config{}, "worker-test", &fakeDockerClient{})
	if err != nil {
		t.Fatal(err)
	}
	var spec notebook.Notebook
	if err := d.ValidateSpec(spec); err == nil || !strings.Contains(err.Error(), "driver.docker.image is required") {
		t.Fatalf("no image: err = %v, want image required", err)
	}
	spec.Spec.Driver.Docker = &manifest.NotebookDockerSpec{DriverDockerSpec: manifest.DriverDockerSpec{Image: "jupyter:test"}}
	if err := d.ValidateSpec(spec); err != nil {
		t.Fatalf("image set: %v", err)
	}
	spec.Spec.Driver.Placement.Runtime = "k8s"
	if err := d.ValidateSpec(spec); err == nil || !strings.Contains(err.Error(), "placement.runtime") {
		t.Fatalf("k8s placement: err = %v, want rejection", err)
	}
}
