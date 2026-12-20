package pipelinedriver

import (
	"encoding/json"
	"fmt"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/proto"
)

// ResolveImage returns the container image of a task from the driver block
// image selects (DockerImage, K8sImage), in the manifest priority order:
//
//	step.driver.<block>.image → pipeline defaults.driver.<block>.image
//
// Must be called by the worker layer before passing ExecSpec to a Driver.
func ResolveImage(task *proto.Task, image func(manifest.DriverSpec) string) (string, error) {
	var step pipeline.Step
	if len(task.Step) > 0 {
		_ = json.Unmarshal(task.Step, &step)
	}
	if img := image(step.Driver); img != "" {
		return img, nil
	}
	var pl pipeline.Pipeline
	if len(task.Pipeline) > 0 {
		_ = json.Unmarshal(task.Pipeline, &pl)
	}
	if pl.Spec.Defaults != nil {
		if img := image(pl.Spec.Defaults.Driver); img != "" {
			return img, nil
		}
	}
	return "", fmt.Errorf("step %q: no image configured in its driver block or spec.defaults.driver", task.StepName)
}

// DockerImage selects driver.docker.image.
func DockerImage(spec manifest.DriverSpec) string {
	if spec.Docker == nil {
		return ""
	}
	return spec.Docker.Image
}

// K8sImage selects driver.k8s.image.
func K8sImage(spec manifest.DriverSpec) string {
	if spec.K8s == nil {
		return ""
	}
	return spec.K8s.Image
}

// ResolveNamespace extracts the required K8s namespace from the task's step
// driver or pipeline defaults. Worker policy validation remains the caller's
// responsibility.
func ResolveNamespace(task *proto.Task) (string, error) {
	var step pipeline.Step
	if len(task.Step) > 0 {
		_ = json.Unmarshal(task.Step, &step)
	}
	if step.Driver.K8s != nil && step.Driver.K8s.Namespace != "" {
		return step.Driver.K8s.Namespace, nil
	}
	var pl pipeline.Pipeline
	if len(task.Pipeline) > 0 {
		_ = json.Unmarshal(task.Pipeline, &pl)
	}
	if pl.Spec.Defaults != nil && pl.Spec.Defaults.Driver.K8s != nil && pl.Spec.Defaults.Driver.K8s.Namespace != "" {
		return pl.Spec.Defaults.Driver.K8s.Namespace, nil
	}
	return "", fmt.Errorf("step %q: k8s namespace is required", task.StepName)
}
