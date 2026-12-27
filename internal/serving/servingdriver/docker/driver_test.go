package docker

import (
	"net/netip"
	"path/filepath"
	"testing"

	network_ "github.com/moby/moby/api/types/network"
	dockerclient "github.com/moby/moby/client"

	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/serving/servingdriver"
)

var demo = hostserver.Server{ProjectID: "project-a", Name: "demo", Port: 18080, ReadyPath: "/"}

func options(t *testing.T, req servingdriver.RunRequest) dockerclient.ContainerCreateOptions {
	t.Helper()
	if req.Driver.Docker == nil {
		req.Driver.Docker = &manifest.DriverDockerSpec{}
	}
	req.Driver.Docker.Image = "model:test"
	if req.Command == nil {
		req.Command = []string{"serve"}
	}
	got, err := New(Config{}, nil).containerCreateOptions(demo, req)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// The container answers on the loopback interface only: what reaches a service from
// the network goes through Piper, which asks who it is.
func TestContainerIsPublishedOnLoopback(t *testing.T) {
	got := options(t, servingdriver.RunRequest{})
	if got.Config.Image != "model:test" || got.HostConfig.NetworkMode != "bridge" {
		t.Fatalf("image = %q, network = %q", got.Config.Image, got.HostConfig.NetworkMode)
	}
	bindings := got.HostConfig.PortBindings[network_.MustParsePort("18080/tcp")]
	if len(bindings) != 1 || bindings[0].HostIP != netip.MustParseAddr("127.0.0.1") || bindings[0].HostPort != "18080" {
		t.Fatalf("PortBindings = %#v", got.HostConfig.PortBindings)
	}
}

func TestDeployAppliesDockerResourcesAndGPUs(t *testing.T) {
	created := options(t, servingdriver.RunRequest{
		Driver: manifest.DriverSpec{Docker: &manifest.DriverDockerSpec{
			CPUs:     "1.5",
			MemLimit: "512m",
			Deploy: &manifest.DockerDeploySpec{Resources: manifest.DockerDeployResources{
				Reservations: &manifest.DockerReservations{Devices: []manifest.DockerDevice{{
					DeviceIDs:    []string{"0", "1"},
					Capabilities: []string{"gpu"},
				}}},
			}},
		}},
	})
	host := created.HostConfig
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
	created := options(t, servingdriver.RunRequest{
		Driver: manifest.DriverSpec{Process: &manifest.DriverProcessSpec{GPUs: "all"}},
	})
	if len(created.HostConfig.Resources.DeviceRequests) != 1 || created.HostConfig.Resources.DeviceRequests[0].Count != -1 {
		t.Fatalf("DeviceRequests = %#v", created.HostConfig.Resources.DeviceRequests)
	}
}

func TestDeployMountsModelDirectoryReadOnly(t *testing.T) {
	modelDir := t.TempDir()
	created := options(t, servingdriver.RunRequest{
		ModelDir: modelDir,
		Env:      map[string]string{"PIPER_MODEL_DIR": servingdriver.ContainerModelDir},
	})
	mounts := created.HostConfig.Mounts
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
	created := options(t, servingdriver.RunRequest{
		Command: []string{"$PIPER_MODEL_DIR/serve", "--model", "${PIPER_MODEL_DIR}", "--name", "$(PIPER_SERVICE_NAME)"},
		Env: map[string]string{
			"PIPER_MODEL_DIR":    servingdriver.ContainerModelDir,
			"PIPER_SERVICE_NAME": "demo",
		},
	})
	cfg := created.Config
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

// Docker needs driver.docker.image, also with an empty placement, and serves
// the model at the read-only container mount.
func TestValidateSpecAndModelDir(t *testing.T) {
	d := New(Config{}, nil)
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
