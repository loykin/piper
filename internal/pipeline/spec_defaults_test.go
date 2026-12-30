package pipeline

import (
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/loykin/piper/internal/manifest"
)

func TestApplyDefaultsMergesRuntimeImageWithStepOptions(t *testing.T) {
	p := &Pipeline{
		Spec: PipelineSpec{
			Defaults: &PipelineDefaults{
				Driver: manifest.DriverSpec{
					Docker: &manifest.DriverDockerSpec{Image: "python:3.12"},
					K8s: &manifest.DriverK8sSpec{
						Image:     "python:3.12",
						Namespace: "jobs",
					},
				},
			},
			Steps: []Step{{
				Name: "train",
				Driver: manifest.DriverSpec{
					Docker: &manifest.DriverDockerSpec{CPUs: "4"},
					K8s:    &manifest.DriverK8sSpec{ImagePullPolicy: "IfNotPresent"},
				},
			}},
		},
	}

	got := p.ApplyDefaults().Spec.Steps[0].Driver
	if got.Docker == nil || got.Docker.Image != "python:3.12" || got.Docker.CPUs != "4" {
		t.Fatalf("docker defaults not merged: %#v", got.Docker)
	}
	if got.K8s == nil || got.K8s.Image != "python:3.12" || got.K8s.Namespace != "jobs" || got.K8s.ImagePullPolicy != "IfNotPresent" {
		t.Fatalf("k8s defaults not merged: %#v", got.K8s)
	}
}

// A step's own pod_template goes on top of the default's
// (manifest.MergePodTemplate).
func TestApplyDefaultsMergesAStepsPodTemplate(t *testing.T) {
	template := func(gpu string) (tpl corev1.PodTemplateSpec) {
		tpl.Spec.NodeSelector = map[string]string{"gpu": gpu, gpu: "yes"}
		return tpl
	}
	p := &Pipeline{Spec: PipelineSpec{
		Defaults: &PipelineDefaults{Driver: manifest.DriverSpec{K8s: &manifest.DriverK8sSpec{Image: "i", PodTemplate: template("default")}}},
		Steps: []Step{
			{Name: "own", Driver: manifest.DriverSpec{K8s: &manifest.DriverK8sSpec{PodTemplate: template("own")}}},
			{Name: "default", Driver: manifest.DriverSpec{K8s: &manifest.DriverK8sSpec{Namespace: "jobs"}}},
		},
	}}
	for _, step := range p.ApplyDefaults().Spec.Steps {
		if got := step.Driver.K8s.PodTemplate.Spec.NodeSelector["gpu"]; got != step.Name {
			t.Errorf("step %s: nodeSelector gpu = %q", step.Name, got)
		}
		if step.Driver.K8s.PodTemplate.Spec.NodeSelector["default"] != "yes" {
			t.Errorf("step %s lost the default's other key", step.Name)
		}
	}
}

func TestReusePrepareNeedsThePreparedDir(t *testing.T) {
	for name, tc := range map[string]struct {
		reuse            bool
		prepare, command string
		ok               bool
	}{
		"both":           {true, "make $PIPER_PREPARED_DIR", "use $PIPER_PREPARED_DIR", true},
		"neither":        {false, "make .venv", "use .venv", true},
		"made elsewhere": {true, "make .venv", "use .venv", false},
		"not reused":     {false, "make .venv", "use $PIPER_PREPARED_DIR", false},
	} {
		p := &Pipeline{Metadata: manifest.ObjectMeta{Name: "p"}, Spec: PipelineSpec{Steps: []Step{{Name: "s", Run: Run{
			ReusePrepare: tc.reuse, Prepare: [][]string{{"sh", "-c", tc.prepare}}, Command: []string{"sh", "-c", tc.command},
		}}}}}
		if err := p.Validate(); (err == nil) != tc.ok {
			t.Errorf("%s = %v", name, err)
		}
	}
}
