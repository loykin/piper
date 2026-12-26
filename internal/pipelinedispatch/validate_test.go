package pipelinedispatch

import (
	"strings"
	"testing"

	"k8s.io/client-go/kubernetes/fake"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/pipeline"
)

func onePipeline(defaults *manifest.DriverSpec, step manifest.DriverSpec) *pipeline.Pipeline {
	pl := &pipeline.Pipeline{
		Metadata: manifest.ObjectMeta{Name: "test"},
		Spec: pipeline.PipelineSpec{Steps: []pipeline.Step{{
			Name: "train", Run: pipeline.Run{Command: []string{"true"}}, Driver: step,
		}}},
	}
	if defaults != nil {
		pl.Spec.Defaults = &pipeline.PipelineDefaults{Driver: *defaults}
	}
	return pl
}

// Each backend is its runtime's pipeline gate: placement.runtime (defaults
// and steps) must be empty or name the backend's runtime, and the steps, as
// resolved with spec.defaults, carry what that runtime needs, also with an
// empty placement.
func TestBackendsValidatePipeline(t *testing.T) {
	baremetal, err := NewBaremetalBackend(BaremetalBackendConfig{Concurrency: 1, PrepareStep: testPrepareStep, Driver: &fakeDirectDriver{}})
	if err != nil {
		t.Fatal(err)
	}
	docker, err := NewDockerBackend(DockerBackendConfig{Concurrency: 1, PrepareStep: testPrepareStep, Driver: &fakeDirectDriver{}})
	if err != nil {
		t.Fatal(err)
	}
	k8s, err := NewK8sBackend(K8sBackendConfig{Client: fake.NewSimpleClientset(), Namespaces: []string{"runs"}, PrepareStep: testPrepareStep})
	if err != nil {
		t.Fatal(err)
	}
	place := func(runtime string) manifest.PlacementSpec { return manifest.PlacementSpec{Runtime: runtime} }
	dockerImage := &manifest.DriverDockerSpec{Image: "runner:test"}
	tests := []struct {
		name      string
		validator pipeline.RuntimeValidator
		defaults  *manifest.DriverSpec
		step      manifest.DriverSpec
		wantErr   string
	}{
		{"baremetal empty", baremetal, nil, manifest.DriverSpec{}, ""},
		{"baremetal own", baremetal, nil, manifest.DriverSpec{Placement: place("baremetal")}, ""},
		{"baremetal other", baremetal, nil, manifest.DriverSpec{Placement: place("k8s")}, `step "train": placement.runtime must be "baremetal" or empty`},
		{"baremetal unknown", baremetal, nil, manifest.DriverSpec{Placement: place("vm")}, "placement.runtime must be"},
		{"baremetal defaults other", baremetal, &manifest.DriverSpec{Placement: place("docker")}, manifest.DriverSpec{Placement: place("baremetal")}, "spec.defaults: placement.runtime"},

		{"docker image", docker, nil, manifest.DriverSpec{Docker: dockerImage}, ""},
		{"docker image from defaults", docker, &manifest.DriverSpec{Docker: dockerImage}, manifest.DriverSpec{Placement: place("docker")}, ""},
		{"docker no image", docker, nil, manifest.DriverSpec{}, "driver.docker.image is required"},
		{"docker k8s image only", docker, nil, manifest.DriverSpec{K8s: &manifest.DriverK8sSpec{Image: "x", Namespace: "runs"}}, "driver.docker.image is required"},
		{"docker other", docker, nil, manifest.DriverSpec{Placement: place("k8s"), Docker: dockerImage}, `placement.runtime must be "docker" or empty`},

		{"k8s ok", k8s, nil, manifest.DriverSpec{K8s: &manifest.DriverK8sSpec{Image: "x", Namespace: "runs"}}, ""},
		{"k8s from defaults", k8s, &manifest.DriverSpec{K8s: &manifest.DriverK8sSpec{Image: "x", Namespace: "runs"}}, manifest.DriverSpec{}, ""},
		{"k8s no image", k8s, nil, manifest.DriverSpec{K8s: &manifest.DriverK8sSpec{Namespace: "runs"}}, "driver.k8s.image is required"},
		{"k8s no block", k8s, nil, manifest.DriverSpec{}, "driver.k8s.image is required"},
		{"k8s no namespace", k8s, nil, manifest.DriverSpec{K8s: &manifest.DriverK8sSpec{Image: "x"}}, "driver.k8s.namespace is required"},
		{"k8s disallowed namespace", k8s, nil, manifest.DriverSpec{K8s: &manifest.DriverK8sSpec{Image: "x", Namespace: "other"}}, `"other" is not in runtime.namespaces`},
		{"k8s other", k8s, nil, manifest.DriverSpec{Placement: place("docker"), K8s: &manifest.DriverK8sSpec{Image: "x", Namespace: "runs"}}, `placement.runtime must be "k8s" or empty`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.validator.ValidatePipeline(onePipeline(tt.defaults, tt.step))
			if tt.wantErr == "" && err != nil {
				t.Fatal(err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("ValidatePipeline() error = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}
