package pipelinedriver

import (
	"encoding/json"
	"testing"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/proto"
)

func TestResolveImagePriority(t *testing.T) {
	cases := []struct {
		name          string
		runtime       string
		stepImage     string
		pipelineImage string
		want          string
		wantErr       bool
	}{
		{name: "docker_step", runtime: "docker", stepImage: "step:1", pipelineImage: "pipeline:1", want: "step:1"},
		{name: "docker_pipeline", runtime: "docker", pipelineImage: "pipeline:1", want: "pipeline:1"},
		{name: "k8s_step", runtime: "k8s", stepImage: "step:1", pipelineImage: "pipeline:1", want: "step:1"},
		{name: "k8s_pipeline", runtime: "k8s", pipelineImage: "pipeline:1", want: "pipeline:1"},
		{name: "missing", runtime: "k8s", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			task := makeImageTestTask(t, tc.runtime, tc.stepImage, tc.pipelineImage)
			got, err := ResolveImage(task, imageOf[tc.runtime])
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("image = %q, want %q", got, tc.want)
			}
		})
	}
}

// The block selector picks one driver block: a k8s image never resolves
// for the docker block.
func TestResolveImageDoesNotCrossDriverBlocks(t *testing.T) {
	task := makeImageTestTask(t, "k8s", "k8s:step", "k8s:default")

	if _, err := ResolveImage(task, DockerImage); err == nil {
		t.Fatal("expected missing docker image error")
	}
}

var imageOf = map[string]func(manifest.DriverSpec) string{"docker": DockerImage, "k8s": K8sImage}

func TestResolveNamespace(t *testing.T) {
	cases := []struct {
		name      string
		namespace string
		want      string
		wantErr   bool
	}{
		{name: "from_step", namespace: "gpu-jobs", want: "gpu-jobs"},
		{name: "missing", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var step pipeline.Step
			if tc.namespace != "" {
				step.Driver.K8s = &manifest.DriverK8sSpec{Namespace: tc.namespace}
			}
			stepJSON, _ := json.Marshal(step)
			task := &proto.Task{StepName: "train", Step: stepJSON}
			got, err := ResolveNamespace(task)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("namespace = %q, want %q", got, tc.want)
			}
		})
	}
}

func makeImageTestTask(t *testing.T, runtime, stepImage, pipelineImage string) *proto.Task {
	t.Helper()
	var step pipeline.Step
	setRuntimeImage(&step.Driver, runtime, stepImage)
	var pl pipeline.Pipeline
	if pipelineImage != "" {
		var defaultsDriver manifest.DriverSpec
		setRuntimeImage(&defaultsDriver, runtime, pipelineImage)
		pl.Spec.Defaults = &pipeline.PipelineDefaults{
			Driver: defaultsDriver,
		}
	}
	stepJSON, _ := json.Marshal(step)
	plJSON, _ := json.Marshal(pl)
	return &proto.Task{StepName: "train", Step: stepJSON, Pipeline: plJSON}
}

func setRuntimeImage(spec *manifest.DriverSpec, block, image string) {
	if block == "docker" {
		spec.Docker = &manifest.DriverDockerSpec{Image: image}
		return
	}
	spec.K8s = &manifest.DriverK8sSpec{Image: image}
}
