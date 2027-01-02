package serving

import (
	"fmt"
	"slices"
	"strings"

	"github.com/loykin/piper/internal/artifact"
	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/upload"
)

// ModelService is the top-level structure for a piper ModelService YAML definition.
type ModelService struct {
	manifest.TypeMeta `yaml:",inline"`
	Metadata          manifest.ObjectMeta `yaml:"metadata"`
	Spec              ModelServiceSpec    `yaml:"spec"`
}

// reservedServiceNames collide with fixed sibling routes under /services
// (history listing, predict proxy — gin prefers the static segment), so a
// service with one of these names could never be fetched or deleted by name.
var reservedServiceNames = []string{"history", "predict"}

func (s ModelService) Validate() error {
	if err := manifest.ValidateTypeMeta(s.TypeMeta, "ModelService"); err != nil {
		return err
	}
	if strings.TrimSpace(s.Metadata.Name) == "" {
		return fmt.Errorf("metadata.name is required")
	}
	if err := manifest.ValidateWorkloadName(s.Metadata.Name); err != nil {
		return err
	}
	if slices.Contains(reservedServiceNames, s.Metadata.Name) {
		return fmt.Errorf("metadata.name %q is reserved", s.Metadata.Name)
	}
	if err := s.Spec.Model.Validate(); err != nil {
		return err
	}
	if len(s.Spec.Run.Command) == 0 {
		return fmt.Errorf("run.command is required")
	}
	if err := manifest.ValidatePrepare(s.Spec.Run.Prepare); err != nil {
		return err
	}
	if s.Spec.Run.Port < 0 || s.Spec.Run.Port > 65535 {
		return fmt.Errorf("run.port must be between 1 and 65535, or left out")
	}
	return s.Spec.Driver.K8s.Validate()
}

type ModelServiceSpec struct {
	Options manifest.SpecOptions       `yaml:"options,omitempty"`
	Model   ModelRef                   `yaml:"model"`
	Run     ModelServiceRun            `yaml:"run"`
	Driver  manifest.ServiceDriverSpec `yaml:"driver"`
}

// ModelServiceRun describes the serving process itself ("what to run").
// Separated from Driver ("where/how to run") to keep concerns clean.
type ModelServiceRun struct {
	Prepare    [][]string `yaml:"prepare,omitempty"` // run before command, at every start
	Command    []string   `yaml:"command"`
	Port       int        `yaml:"port,omitempty"`        // left out: the driver chooses
	HealthPath string     `yaml:"health_path,omitempty"` // readiness check path (default: "/")
}

// ModelRef names the model folder a service serves: exactly one of an
// artifact of a Pipeline run in this project or an upload in this project.
// There is no raw location (docs/design/project-isolation.md §2.1).
type ModelRef struct {
	// FromArtifact references an artifact produced by a Pipeline run.
	FromArtifact *artifact.Ref `yaml:"from_artifact,omitempty"`
	// FromUpload is the name of an upload in this project.
	FromUpload string `yaml:"from_upload,omitempty"`
}

// Validate requires exactly one source and a valid upload name.
func (m ModelRef) Validate() error {
	if (m.FromArtifact == nil) == (m.FromUpload == "") {
		return fmt.Errorf("exactly one of model.from_artifact or model.from_upload is required")
	}
	if m.FromUpload != "" {
		if err := upload.ValidateName(m.FromUpload); err != nil {
			return fmt.Errorf("model.from_upload: %w", err)
		}
	}
	return nil
}

// Label is the short model description stored on the service row
// (services.artifact): "<step>/<artifact>" or "upload:<name>".
func (m ModelRef) Label() string {
	if m.FromArtifact != nil {
		return m.FromArtifact.Step + "/" + m.FromArtifact.Artifact
	}
	return "upload:" + m.FromUpload
}

// ContainerModelDir is where a container has the model.
const ContainerModelDir = "/piper/model"

// server is what a driver runs for the service. PIPER_MODEL_DIR carries the folder.
func (s ModelService) server(model folderserver.Folder) folderserver.Spec {
	return folderserver.Spec{
		ProjectID:  s.Metadata.ProjectID,
		Name:       s.Metadata.Name,
		Folder:     model,
		FolderEnv:  "PIPER_MODEL_DIR",
		MountPath:  ContainerModelDir,
		Prepare:    s.Spec.Run.Prepare,
		Command:    s.Spec.Run.Command,
		Port:       s.Spec.Run.Port,
		HealthPath: s.Spec.Run.HealthPath,
		Options:    s.Spec.Options,
		Driver:     s.Spec.Driver,
	}
}
