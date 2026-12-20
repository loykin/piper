package manifest

import "fmt"

// Runtime names: the values of a manifest's placement.runtime and of the
// server's runtime.type. Each installation owns exactly one runtime, chosen
// once at composition (internal/execplane/runtime_composition.go); outside
// composition and config validation, code passes these names as values and
// never branches on them (scripts/check-runtime-names.sh).
const (
	RuntimeBaremetal = "baremetal"
	RuntimeDocker    = "docker"
	RuntimeK8s       = "k8s"
)

// ValidateRuntimePlacement requires an explicit placement.runtime to name
// ownedRuntime, the one runtime this installation runs. Empty means that
// owned runtime.
func ValidateRuntimePlacement(p PlacementSpec, ownedRuntime string) error {
	if p.Runtime != "" && p.Runtime != ownedRuntime {
		return fmt.Errorf("placement.runtime must be %q or empty", ownedRuntime)
	}
	return nil
}
