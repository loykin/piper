// Package docker starts services in containers.
package docker

import (
	"context"
	"fmt"
	"net/netip"
	"path/filepath"
	"strconv"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	network_ "github.com/moby/moby/api/types/network"
	dockerclient "github.com/moby/moby/client"

	dockerinfra "github.com/loykin/piper/internal/docker"
	"github.com/loykin/piper/internal/hostserver"
	hostdocker "github.com/loykin/piper/internal/hostserver/docker"
	"github.com/loykin/piper/internal/manifest"
	iprocess "github.com/loykin/piper/internal/process"
	"github.com/loykin/piper/internal/serving/servingdriver"
)

// Config holds the Docker serving runtime configuration.
type Config struct {
	Network string // docker network name (default: "bridge")
}

// Driver implements servingdriver.Driver on engine.
type Driver struct {
	cfg    Config
	engine *hostdocker.Engine
}

var _ servingdriver.Driver = (*Driver)(nil)

func New(cfg Config, engine *hostdocker.Engine) *Driver {
	if cfg.Network == "" {
		cfg.Network = "bridge"
	}
	return &Driver{cfg: cfg, engine: engine}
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

// Run implements servingdriver.Driver.
func (d *Driver) Run(ctx context.Context, s hostserver.Server, req servingdriver.RunRequest, onExit func(hostserver.Exit)) error {
	options, err := d.containerCreateOptions(s, req)
	if err != nil {
		return err
	}
	return d.engine.Run(ctx, s, options, onExit)
}

func (d *Driver) containerCreateOptions(s hostserver.Server, req servingdriver.RunRequest) (dockerclient.ContainerCreateOptions, error) {
	var none dockerclient.ContainerCreateOptions
	resources, err := dockerinfra.ResourcesFromDriverDocker(req.Driver.Docker)
	if err != nil {
		return none, err
	}
	if p := req.Driver.Process; p != nil && p.GPUs != "" && len(resources.Resources.DeviceRequests) == 0 {
		gpuRequest, err := dockerinfra.GPUDeviceRequestFromSelector(p.GPUs)
		if err != nil {
			return none, err
		}
		resources.Resources.DeviceRequests = append(resources.Resources.DeviceRequests, gpuRequest)
	}
	var mounts []mount.Mount
	if req.ModelDir != "" {
		modelDir, err := filepath.Abs(req.ModelDir)
		if err != nil {
			return none, fmt.Errorf("docker serving: resolve model directory: %w", err)
		}
		mounts = append(mounts, mount.Mount{
			Type:     mount.TypeBind,
			Source:   modelDir,
			Target:   servingdriver.ContainerModelDir,
			ReadOnly: true,
		})
	}
	env := make([]string, 0, len(req.Env))
	for k, v := range req.Env {
		env = append(env, k+"="+v)
	}
	// Expand $VAR / ${VAR} / $(VAR) against the container's own env, as the
	// baremetal supervisor and the k8s driver do, so one run.command works on
	// every runtime (PIPER_MODEL_DIR is the container mount path here).
	command := iprocess.ExpandArgs(req.Command, req.Env)
	port := network_.MustParsePort(fmt.Sprintf("%d/tcp", s.Port))
	return dockerclient.ContainerCreateOptions{
		Config: &container.Config{
			Image:        req.Driver.Docker.Image,
			Cmd:          command[1:],
			Entrypoint:   []string{command[0]},
			Env:          env,
			ExposedPorts: network_.PortSet{port: struct{}{}},
		},
		HostConfig: &container.HostConfig{
			NetworkMode: container.NetworkMode(d.cfg.Network),
			// Loopback only, like the notebook driver: the endpoint Piper
			// records and proxies is http://127.0.0.1:<port>. Docker's default
			// (no HostIP) publishes on every host interface, which exposes the
			// model to the network without Piper's authentication.
			PortBindings: network_.PortMap{port: []network_.PortBinding{{HostIP: netip.MustParseAddr("127.0.0.1"), HostPort: strconv.Itoa(s.Port)}}},
			Resources:    resources.Resources,
			ShmSize:      resources.ShmSize,
			Mounts:       mounts,
		},
	}, nil
}
