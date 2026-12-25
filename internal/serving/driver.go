package serving

import (
	"context"
	"errors"

	"github.com/loykin/piper/internal/proto"
)

// ErrModelNotFound marks a model reference that names nothing: a run, an
// artifact with no objects, or an upload that does not exist in the
// project. The resolver (internal/artifact) returns it before anything
// touches a running version, and the handlers answer 400 with its message.
var ErrModelNotFound = errors.New("model not found")

// ModelPlan is how a service's workload gets its model folder. It is built
// only by internal/access (HostModels, FetchModels) for the installation's
// runtime;
// exactly one field is set.
type ModelPlan struct {
	// HostDir is the folder on the Piper host: baremetal serves it as
	// $PIPER_MODEL_DIR, docker bind-mounts it read-only at
	// servingdriver.ContainerModelDir.
	HostDir string
	// Fetch is set for k8s: an init container downloads Key through
	// Access (the installation's /store and the project token).
	Fetch *ModelFetch
}

// ModelFetch names the folder a k8s workload downloads and the store access
// it downloads it with.
type ModelFetch struct {
	Access proto.Access
	Key    string
}

// ResolvedModel is the model folder a driver serves at $PIPER_MODEL_DIR.
type ResolvedModel struct {
	// RunID is the run the artifact came from; empty for an upload.
	RunID string
	ModelPlan
}

// Driver abstracts the installation-owned runtime that executes a service.
// Piper calls it in-process; implementations talk directly to Kubernetes,
// Docker, or the local process supervisor.
type Driver interface {
	// ValidateSpec is the runtime's only gate for a service: it rejects a
	// spec this runtime cannot run before Manager touches any record, so
	// the caller gets a 400 instead of a failed service. Every
	// implementation checks placement.runtime against its own runtime and
	// what it needs from its driver block (docker: an image; k8s: an image
	// and a namespace in runtime.namespaces).
	ValidateSpec(spec ModelService) error
	Deploy(ctx context.Context, spec ModelService, model ResolvedModel, yamlStr string) (*Service, error)
	// Stop ends the deployment. Once it returns nil the driver reports no
	// status for that deployment any more: Manager writes "stopped" then, and
	// the next Deploy of the name is a new deployment.
	Stop(ctx context.Context, svc *Service) error
}
