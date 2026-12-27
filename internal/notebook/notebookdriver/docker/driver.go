// Package docker starts notebook servers in containers.
package docker

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	network_ "github.com/moby/moby/api/types/network"
	dockerclient "github.com/moby/moby/client"

	dockerinfra "github.com/loykin/piper/internal/docker"
	"github.com/loykin/piper/internal/hostserver"
	hostdocker "github.com/loykin/piper/internal/hostserver/docker"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/notebookdriver"
)

const (
	dockerNotebookPort  = "8888/tcp"
	dockerNotebookUmask = "umask 0000"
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

// Driver implements notebookdriver.Driver on engine.
type Driver struct {
	cfg    Config
	engine *hostdocker.Engine
}

var _ notebookdriver.Driver = (*Driver)(nil)

func New(cfg Config, engine *hostdocker.Engine) (*Driver, error) {
	normalized, err := normalizeDockerConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &Driver{cfg: normalized, engine: engine}, nil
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

// Env is in the image.
func (r *Driver) Env(notebook.Notebook, string) string { return "" }

// Run implements notebookdriver.Driver.
func (r *Driver) Run(ctx context.Context, s hostserver.Server, req notebookdriver.RunRequest, onExit func(hostserver.Exit)) error {
	options, err := r.containerCreateOptions(req, s.Port)
	if err != nil {
		return err
	}
	// The container runs as its image's user (jovyan, uid 1000, for the
	// jupyter images), not the server's uid; on a Linux daemon the bind mount
	// keeps host ownership, so the work dir must be writable by any uid.
	// Files the container creates are owned by that uid on the host.
	if err := os.Chmod(req.WorkDir, 0777); err != nil {
		return fmt.Errorf("make notebook work dir writable: %w", err)
	}
	return r.engine.Run(ctx, s, options, onExit)
}

func (r *Driver) containerCreateOptions(req notebookdriver.RunRequest, hostPort int) (dockerclient.ContainerCreateOptions, error) {
	ds := req.Spec.Spec.Driver.Docker
	tmpfs := make(map[string]string, len(ds.Tmpfs))
	for _, path := range ds.Tmpfs {
		tmpfs[path] = ""
	}

	resources, err := dockerinfra.ResourcesFromDriverDocker(&ds.DriverDockerSpec)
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

	prepSteps := req.Spec.Spec.Prepare.RunSteps()
	// umask 0000: the work dir is bind-mounted 0777 (see Run) and what the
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
		Config: &container.Config{
			Entrypoint:   entrypoint,
			Image:        ds.Image,
			Cmd:          cmd,
			User:         user,
			WorkingDir:   notebook.ContainerWorkDir,
			Env:          req.ExtraEnv,
			ExposedPorts: network_.PortSet{port: struct{}{}},
		},
		HostConfig: &container.HostConfig{
			NetworkMode:    container.NetworkMode(network),
			PortBindings:   network_.PortMap{port: []network_.PortBinding{{HostIP: netip.MustParseAddr("127.0.0.1"), HostPort: strconv.Itoa(hostPort)}}},
			ReadonlyRootfs: readOnly,
			Tmpfs:          tmpfs,
			CapDrop:        []string{"ALL"},
			SecurityOpt:    []string{"no-new-privileges"},
			ShmSize:        resources.ShmSize,
			Resources:      resources.Resources,
			Mounts:         mounts,
		},
	}, nil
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
