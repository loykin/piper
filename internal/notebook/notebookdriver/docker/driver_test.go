package docker

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/network"

	dockerinfra "github.com/loykin/piper/internal/docker"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/notebookdriver"
)

func TestDockerRuntimeContainerCreateOptions(t *testing.T) {
	root := t.TempDir()
	datasets := filepath.Join(root, "datasets")
	if err := os.Mkdir(datasets, 0755); err != nil {
		t.Fatal(err)
	}
	rt, err := New(Config{
		Network: "bridge",
		Volumes: []Volume{{
			Name:          "datasets",
			HostPath:      datasets,
			ContainerPath: "/mnt/datasets",
			ReadOnly:      true,
		}},
	}, nil)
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

	opts, err := rt.containerCreateOptions(notebookdriver.RunRequest{
		Spec:    spec,
		WorkDir: t.TempDir(),
		Token:   "",
		BaseURL: "/notebooks/analysis/proxy/",
	}, 18888)
	if err != nil {
		t.Fatalf("container options: %v", err)
	}
	if opts.Config.Image != "jupyter/scipy-notebook:latest" {
		t.Fatalf("image = %q", opts.Config.Image)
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
	rt, err := New(Config{}, nil)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	var spec notebook.Notebook
	spec.Metadata.Name = "analysis"
	spec.Spec.Driver.Docker = &manifest.NotebookDockerSpec{
		DriverDockerSpec: manifest.DriverDockerSpec{Image: "jupyter:test"},
		Volumes:          []string{"host-root"},
	}

	if _, err := rt.containerCreateOptions(notebookdriver.RunRequest{
		Spec:    spec,
		WorkDir: t.TempDir(),
		Token:   "",
		BaseURL: "/notebooks/analysis/proxy/",
	}, 18888); err == nil || !strings.Contains(err.Error(), `"host-root" is not allowed`) {
		t.Fatalf("err = %v, want an unallowed volume", err)
	}
}

func TestDockerRuntimePrepWrapsLaunchCommand(t *testing.T) {
	rt, err := New(Config{}, nil)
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

	opts, err := rt.containerCreateOptions(notebookdriver.RunRequest{
		Spec:    spec,
		WorkDir: t.TempDir(),
		Token:   "",
		BaseURL: "/notebooks/analysis/proxy/",
	}, 18888)
	if err != nil {
		t.Fatalf("container options: %v", err)
	}
	if len(opts.Config.Entrypoint) != 1 || opts.Config.Entrypoint[0] != "/bin/sh" {
		t.Fatalf("entrypoint = %#v", opts.Config.Entrypoint)
	}
	if len(opts.Config.Cmd) < 2 || opts.Config.Cmd[0] != "-lc" {
		t.Fatalf("cmd = %#v", opts.Config.Cmd)
	}
	if !strings.Contains(opts.Config.Cmd[1], "umask 0000\n") {
		t.Fatalf("wrapped script = %q, want umask 0000", opts.Config.Cmd[1])
	}
	if !slices.Contains(opts.Config.Cmd[2:], "echo docker prep") {
		t.Fatalf("script parameters = %q", opts.Config.Cmd[2:])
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
	all, err := dockerinfra.ResourcesFromDriverDocker(allDS)
	if err != nil {
		t.Fatal(err)
	}
	if all.Resources.DeviceRequests[0].Count != -1 {
		t.Fatalf("all GPU count = %d", all.Resources.DeviceRequests[0].Count)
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
	selected, err := dockerinfra.ResourcesFromDriverDocker(selectedDS)
	if err != nil {
		t.Fatal(err)
	}
	if got := selected.Resources.DeviceRequests[0].DeviceIDs; len(got) != 2 || got[0] != "0" || got[1] != "1" {
		t.Fatalf("GPU ids = %#v", got)
	}
}

// The docker backend needs driver.docker.image, also with an empty
// placement; another runtime's placement is rejected.
func TestValidateSpecRequiresDockerImage(t *testing.T) {
	d, err := New(Config{}, nil)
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
