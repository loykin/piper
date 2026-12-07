package notebook

import (
	"fmt"
	"slices"
	"strings"

	"github.com/loykin/piper/internal/manifest"
)

// Validate checks a Notebook manifest that will provision its own new
// volume — spec.volume.size is required for k8s so Manager.Create has what
// it needs to provision the PVC.
func (n Notebook) Validate() error {
	return n.validate(true)
}

// ValidateForExistingVolume checks a Notebook manifest that will instead be
// bound to an already-provisioned volume (Manager.CreateWithVolume).
// spec.volume.size describes provisioning a *new* volume and is never read
// on this path — the real volume comes from the existing NotebookVolume
// record — so it isn't required here even though Validate requires it.
func (n Notebook) ValidateForExistingVolume() error {
	return n.validate(false)
}

// reservedNotebookNames collide with fixed sibling routes under /notebooks
// (gin prefers the static segment), so a notebook with one of these names
// could never be fetched by name.
var reservedNotebookNames = []string{"history"}

func (n Notebook) validate(requireVolumeSize bool) error {
	if err := manifest.ValidateTypeMeta(n.TypeMeta, "Notebook"); err != nil {
		return err
	}
	if strings.TrimSpace(n.Metadata.Name) == "" {
		return fmt.Errorf("metadata.name is required")
	}
	if err := manifest.ValidateWorkloadName(n.Metadata.Name); err != nil {
		return err
	}
	if slices.Contains(reservedNotebookNames, n.Metadata.Name) {
		return fmt.Errorf("metadata.name %q is reserved", n.Metadata.Name)
	}
	if err := n.Spec.Driver.K8s.Validate(); err != nil {
		return err
	}
	switch n.Spec.Driver.Placement.Runtime {
	case "baremetal":
	case "docker":
		if n.Spec.Driver.Docker == nil || n.Spec.Driver.Docker.Image == "" {
			return fmt.Errorf("driver.docker.image is required")
		}
	case "k8s":
		if n.Spec.Driver.K8s == nil || n.Spec.Driver.K8s.Image == "" {
			return fmt.Errorf("driver.k8s.image is required")
		}
		if n.Spec.Driver.K8s.Namespace == "" {
			return fmt.Errorf("driver.k8s.namespace is required")
		}
		if requireVolumeSize && (n.Spec.Volume == nil || n.Spec.Volume.Size == "") {
			return fmt.Errorf("volume.size is required for k8s")
		}
	case "":
		// Empty runtime is the API-level auto-assignment mode. Interactive
		// clients should send the runtime they display when they need the
		// selected worker infrastructure to be deterministic.
	default:
		return fmt.Errorf("unsupported driver.placement.runtime %q", n.Spec.Driver.Placement.Runtime)
	}
	return nil
}

// Notebook is the top-level structure of a piper Notebook YAML definition.
type Notebook struct {
	manifest.TypeMeta `yaml:",inline"`
	Metadata          manifest.ObjectMeta `yaml:"metadata"`
	Spec              NotebookSpec        `yaml:"spec"`
}

// Name returns the notebook name from metadata.
func (n Notebook) Name() string { return n.Metadata.Name }

// StorageSize returns the PVC storage size from the volume spec, or empty if unset.
func (n Notebook) StorageSize() string {
	if n.Spec.Volume != nil {
		return n.Spec.Volume.Size
	}
	return ""
}

func (n Notebook) StorageClass() string {
	if n.Spec.Volume != nil {
		return n.Spec.Volume.StorageClass
	}
	return ""
}

func (n Notebook) K8sNamespace() string {
	if n.Spec.Driver.K8s != nil {
		return n.Spec.Driver.K8s.Namespace
	}
	return ""
}

// GPURequest returns a GPU device-ID selector string used to route the notebook
// to the configured runtime.
//
// For process: driver.process.gpus field (e.g. "0,1" or "all").
// For docker: device_ids of the first gpu-capable device, or empty if only count is set.
// For k8s: always empty (node selection via driver.k8s.pod_template.spec.nodeSelector).
func (n Notebook) GPURequest() string {
	if p := n.Spec.Driver.Process; p != nil && p.GPUs != "" {
		return p.GPUs
	}
	if d := n.Spec.Driver.Docker; d != nil && d.Deploy != nil && d.Deploy.Resources.Reservations != nil {
		for _, dev := range d.Deploy.Resources.Reservations.Devices {
			if !slices.Contains(dev.Capabilities, "gpu") {
				continue
			}
			if len(dev.DeviceIDs) > 0 {
				return strings.Join(dev.DeviceIDs, ",")
			}
			return ""
		}
	}
	return ""
}

type NotebookSpec struct {
	Options manifest.SpecOptions        `yaml:"options,omitempty"`
	Prepare *NotebookPrepareSpec        `yaml:"prepare,omitempty"`
	Volume  *VolumeSpec                 `yaml:"volume,omitempty"`
	Driver  manifest.NotebookDriverSpec `yaml:"driver"`
}

// VolumeSpec describes notebook-specific persistent storage.
type VolumeSpec struct {
	Size         string `yaml:"size,omitempty"`
	StorageClass string `yaml:"storage_class,omitempty"` // K8s storage class
}

// NotebookPrepareSpec describes pre-start work that can run before notebook launch.
type NotebookPrepareSpec struct {
	Presets []string              `yaml:"presets,omitempty"`
	Steps   []NotebookPrepareStep `yaml:"steps,omitempty"`
}

// NotebookPrepareStep represents one explicit pre-start action.
// Backend may be empty (applies to all backends) or one of: process, docker, k8s.
type NotebookPrepareStep struct {
	Type    string   `yaml:"type,omitempty"`
	Backend string   `yaml:"backend,omitempty"`
	Command []string `yaml:"command,omitempty"`
}
