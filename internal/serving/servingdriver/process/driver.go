// Package process starts services as processes of this host.
package process

import (
	"context"

	"github.com/loykin/piper/internal/hostserver"
	hostprocess "github.com/loykin/piper/internal/hostserver/process"
	"github.com/loykin/piper/internal/manifest"
	processinfra "github.com/loykin/piper/internal/process"
	"github.com/loykin/piper/internal/serving/servingdriver"
)

// Driver implements servingdriver.Driver on engine.
type Driver struct{ engine *hostprocess.Engine }

var _ servingdriver.Driver = (*Driver)(nil)

func New(engine *hostprocess.Engine) *Driver { return &Driver{engine: engine} }

// ValidateSpec accepts a service placed on baremetal: a host process needs
// nothing from the manifest's driver blocks.
func (d *Driver) ValidateSpec(spec manifest.DriverSpec) error {
	return manifest.ValidateRuntimePlacement(spec.Placement, manifest.RuntimeBaremetal)
}

// ModelDir is the host folder itself.
func (d *Driver) ModelDir(hostDir string) string { return hostDir }

// Run implements servingdriver.Driver.
func (d *Driver) Run(ctx context.Context, s hostserver.Server, req servingdriver.RunRequest, onExit func(hostserver.Exit)) error {
	spec := processinfra.ProcessSpec{Command: processinfra.ExpandArgs(req.Command, req.Env), Env: req.Env}
	if req.Driver.Process != nil {
		spec.GPUs = req.Driver.Process.GPUs
	}
	return d.engine.Run(ctx, s, spec, onExit)
}
