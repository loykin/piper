package notebook

import (
	"fmt"
	"slices"
	"strings"

	"github.com/loykin/piper/internal/manifest"
)

// reservedNotebookNames collide with fixed sibling routes under /notebooks
// (gin prefers the static segment), so a notebook with one of these names
// could never be fetched by name.
var reservedNotebookNames = []string{"history"}

// Validate checks the parts of a Notebook manifest every runtime shares.
// What the installation's runtime needs (placement.runtime, its driver
// block, a new volume's size) is the runtime driver's to check
// (Driver.ValidateSpec, Driver.ValidateNewVolume).
func (n Notebook) Validate() error {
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
	if err := n.Spec.Driver.K8s.RejectExposure(); err != nil {
		return err
	}
	if err := n.Spec.Driver.K8s.Validate(); err != nil {
		return err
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

// NotebookPrepareStep represents one explicit pre-start action. Every
// runtime runs every step.
type NotebookPrepareStep struct {
	Type    string   `yaml:"type,omitempty"`
	Command []string `yaml:"command,omitempty"`
}
