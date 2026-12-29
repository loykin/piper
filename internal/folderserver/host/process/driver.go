// Package process starts servers as processes of this host.
package process

import (
	"context"

	"github.com/loykin/piper/internal/folderserver/host"
	"github.com/loykin/piper/internal/hostserver"
	hostprocess "github.com/loykin/piper/internal/hostserver/process"
	"github.com/loykin/piper/internal/manifest"
	processinfra "github.com/loykin/piper/internal/process"
)

// Driver implements host.Backend on engine.
type Driver struct{ engine *hostprocess.Engine }

var _ host.Backend = (*Driver)(nil)

func New(engine *hostprocess.Engine) *Driver { return &Driver{engine: engine} }

// ValidateSpec accepts a server placed on baremetal: a host process needs
// nothing from the manifest's driver blocks.
func (d *Driver) ValidateSpec(spec manifest.DriverSpec) error {
	return manifest.ValidateRuntimePlacement(spec.Placement, manifest.RuntimeBaremetal)
}

// FolderPath is the host folder itself.
func (d *Driver) FolderPath(hostDir, _ string) string { return hostDir }

// Run implements host.Backend.
func (d *Driver) Run(ctx context.Context, s hostserver.Server, req host.RunRequest, onExit func(hostserver.Exit)) error {
	spec := processinfra.ProcessSpec{Command: processinfra.ExpandArgs(req.Command, req.Env), Env: req.Env}
	if req.Driver.Process != nil {
		spec.GPUs = req.Driver.Process.GPUs
	}
	return d.engine.Run(ctx, s, spec, onExit)
}
