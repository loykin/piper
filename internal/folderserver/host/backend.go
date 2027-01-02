package host

import (
	"context"

	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/manifest"
)

// Backend is what a host runtime (docker, a process) adds to a server: how its
// hostserver engine starts one. Its life is hostserver.Runtime's. The composition
// root picks one.
type Backend interface {
	// ValidateSpec rejects a driver block this backend cannot run:
	// placement.runtime must be empty or name the backend's runtime, plus
	// what the backend needs from its own block (docker: an image).
	ValidateSpec(manifest.ServiceDriverSpec) error
	// FolderPath is where the program reads the folder: a process at its place
	// on the host, a container at the read-only mount.
	FolderPath(hostDir, mountPath string) string
	// Run is hostserver.Launch.Run of the server.
	Run(ctx context.Context, s hostserver.Server, req RunRequest, onExit func(hostserver.Exit)) error
}

// RunRequest is what one server runs.
type RunRequest struct {
	Driver    manifest.ServiceDriverSpec
	Command   []string // as folderserver.Spec.Argv gives it
	Env       map[string]string
	HostDir   string // the folder on the host; "" when there is none
	MountPath string // see Backend.FolderPath
}
