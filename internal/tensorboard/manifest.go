// Package tensorboard runs TensorBoards: a person looks at the event files of a run's
// artifact until they delete it. It shares the drivers that run a program over a stored
// folder with serving (internal/folderserver) and nothing else.
package tensorboard

import (
	"fmt"

	"github.com/loykin/piper/internal/artifact"
	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/manifest"
)

const kind = "TensorBoard"

// Manifest is a TensorBoard YAML definition.
type Manifest struct {
	manifest.TypeMeta `yaml:",inline"`
	Metadata          manifest.ObjectMeta `yaml:"metadata"`
	Spec              Spec                `yaml:"spec"`
}

type Spec struct {
	Options manifest.SpecOptions `yaml:"options,omitempty"`
	Logs    Logs                 `yaml:"logs"`
	Run     Run                  `yaml:"run"`
	Driver  manifest.DriverSpec  `yaml:"driver"`
}

// Logs names the folder with the event files.
type Logs struct {
	FromArtifact *artifact.Ref `yaml:"from_artifact"`
}

// Run is the program. It listens on $PIPER_SERVICE_PORT, which the driver chooses.
type Run struct {
	Prepare [][]string `yaml:"prepare,omitempty"` // run before command, at every start
	Command []string   `yaml:"command"`
}

// Parse decodes and validates one TensorBoard manifest.
func Parse(data []byte) (*Manifest, error) {
	var m Manifest
	if err := manifest.DecodeStrict(data, &m); err != nil {
		return nil, fmt.Errorf("parse TensorBoard YAML: %w", err)
	}
	if err := manifest.RequireTypeMeta(m.TypeMeta, kind); err != nil {
		return nil, err
	}
	if err := m.validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

func (m *Manifest) validate() error {
	if err := manifest.ValidateWorkloadName(m.Metadata.Name); err != nil {
		return err
	}
	if m.Spec.Logs.FromArtifact == nil {
		return fmt.Errorf("logs.from_artifact is required")
	}
	if len(m.Spec.Run.Command) == 0 {
		return fmt.Errorf("run.command is required")
	}
	if err := manifest.ValidatePrepare(m.Spec.Run.Prepare); err != nil {
		return err
	}
	return m.Spec.Driver.K8s.Validate()
}

// server is what a driver runs. PIPER_LOG_DIR carries the folder.
func (m *Manifest) server(projectID string, logs folderserver.Folder) folderserver.Spec {
	driver := manifest.ServiceDriverSpec{
		Placement: m.Spec.Driver.Placement,
		Docker:    m.Spec.Driver.Docker,
		Process:   m.Spec.Driver.Process,
	}
	if k8s := m.Spec.Driver.K8s; k8s != nil {
		driver.K8s = &manifest.ServiceK8sSpec{DriverK8sSpec: *k8s}
	}
	return folderserver.Spec{
		ProjectID: projectID,
		Name:      m.Metadata.Name,
		Folder:    logs,
		FolderEnv: "PIPER_LOG_DIR",
		MountPath: "/piper/logs",
		Prepare:   m.Spec.Run.Prepare,
		Command:   m.Spec.Run.Command,
		Options:   m.Spec.Options,
		Driver:    driver,
	}
}
