// Package pipelinedispatch holds the execution backends that run dispatched
// pipeline tasks on a runtime; each implements queue.ExecutionBackend.
package pipelinedispatch

import (
	"fmt"
	"slices"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/pipeline"
	pdriver "github.com/loykin/piper/internal/pipeline/pipelinedriver"
)

// Each backend is the pipeline.RuntimeValidator of its runtime: the one
// gate a pipeline passes before a run starts or a template version is
// submitted. It checks placement.runtime (defaults and every step), and what
// the runtime needs from its own driver block, on the steps as resolved
// with spec.defaults.

var (
	_ pipeline.RuntimeValidator = (*BaremetalBackend)(nil)
	_ pipeline.RuntimeValidator = (*DockerBackend)(nil)
	_ pipeline.RuntimeValidator = (*K8sBackend)(nil)
)

// ValidatePipeline accepts any pipeline placed on baremetal: a subprocess
// needs nothing from the manifest's driver blocks.
func (b *BaremetalBackend) ValidatePipeline(pl *pipeline.Pipeline) error {
	_, err := resolvedSteps(pl, manifest.RuntimeBaremetal)
	return err
}

// ValidatePipeline requires every step to resolve a driver.docker.image.
func (b *DockerBackend) ValidatePipeline(pl *pipeline.Pipeline) error {
	steps, err := resolvedSteps(pl, manifest.RuntimeDocker)
	if err != nil {
		return err
	}
	for _, s := range steps {
		if pdriver.DockerImage(s.Driver) == "" {
			return fmt.Errorf("step %q: driver.docker.image is required", s.Name)
		}
	}
	return nil
}

// ValidatePipeline requires every step to resolve a driver.k8s.image and a
// driver.k8s.namespace in runtime.namespaces.
func (b *K8sBackend) ValidatePipeline(pl *pipeline.Pipeline) error {
	steps, err := resolvedSteps(pl, manifest.RuntimeK8s)
	if err != nil {
		return err
	}
	for _, s := range steps {
		if pdriver.K8sImage(s.Driver) == "" {
			return fmt.Errorf("step %q: driver.k8s.image is required", s.Name)
		}
		if s.Driver.K8s.Namespace == "" {
			return fmt.Errorf("step %q: driver.k8s.namespace is required", s.Name)
		}
		if !slices.Contains(b.namespaces, s.Driver.K8s.Namespace) {
			return fmt.Errorf("step %q: driver.k8s.namespace %q is not in runtime.namespaces", s.Name, s.Driver.K8s.Namespace)
		}
	}
	return nil
}

// resolvedSteps checks placement.runtime of spec.defaults and of every step
// against owned, and returns the steps resolved with spec.defaults.
func resolvedSteps(pl *pipeline.Pipeline, owned string) ([]pipeline.Step, error) {
	if pl == nil {
		return nil, fmt.Errorf("pipeline is required")
	}
	if pl.Spec.Defaults != nil {
		if err := manifest.ValidateRuntimePlacement(pl.Spec.Defaults.Driver.Placement, owned); err != nil {
			return nil, fmt.Errorf("spec.defaults: %w", err)
		}
	}
	steps := pl.ApplyDefaults().Spec.Steps
	for _, s := range steps {
		if err := manifest.ValidateRuntimePlacement(s.Driver.Placement, owned); err != nil {
			return nil, fmt.Errorf("step %q: %w", s.Name, err)
		}
	}
	return steps, nil
}
