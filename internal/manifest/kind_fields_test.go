package manifest_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/tensorboard"
)

// A kind accepts a setting only if it has it: one that nothing would apply is
// an unknown field, not ignored.
func TestEachKindHasItsOwnFields(t *testing.T) {
	const head = "apiVersion: piper/v1\nmetadata: {name: x}\n"
	kinds := map[string]struct {
		parse func(string) error
		text  string
	}{
		"step": {func(text string) error { _, err := pipeline.Parse([]byte(text)); return err },
			head + "kind: Pipeline\nspec: {steps: [{name: a, run: {command: [x]}, FIELDS}]}"},
		// A default that every step overrides is read by nothing else.
		"defaults": {func(text string) error { _, err := pipeline.Parse([]byte(text)); return err },
			head + "kind: Pipeline\nspec: {defaults: {FIELDS}, steps: [{name: a, run: {command: [x]}, driver: {k8s: {image: i}}}]}"},
		"notebook": {func(text string) error { _, err := notebook.Parse([]byte(text)); return err },
			head + "kind: Notebook\nspec: {FIELDS}"},
		"service": {func(text string) error { _, err := serving.Parse([]byte(text)); return err },
			head + "kind: ModelService\nspec: {model: {from_upload: m}, run: {command: [x]}, FIELDS}"},
		"tensorboard": {func(text string) error { _, err := tensorboard.Parse([]byte(text)); return err },
			head + "kind: TensorBoard\nspec: {logs: {from_artifact: {pipeline: p, step: s, artifact: a, run: r}}, run: {command: [x]}, FIELDS}"},
	}
	for field, tc := range map[string]struct{ text, kinds string }{
		"env":               {"options: {env: [{name: A, value: b}]}", "step notebook service tensorboard"},
		"timeout":           {"options: {timeout: 5}", "step"},
		"image":             {"driver: {k8s: {image: i}}", "step defaults notebook service tensorboard"},
		"namespace":         {"driver: {k8s: {namespace: n}}", "step defaults notebook service tensorboard"},
		"image_pull_policy": {"driver: {k8s: {image_pull_policy: Always}}", "step defaults notebook service tensorboard"},
		"resources":         {"driver: {k8s: {resources: {cpu: '1', memory: 1Gi, gpu: '1'}}}", "step defaults notebook service tensorboard"},
		"pod_template":      {"driver: {k8s: {pod_template: {spec: {nodeSelector: {a: b}}}}}", "step defaults notebook service tensorboard"},
		"replicas":          {"driver: {k8s: {replicas: 2}}", "service"},
		"service_template":  {"driver: {k8s: {service_template: {}}}", "service"},
		"ingress_template":  {"driver: {k8s: {ingress_template: {}}}", "service"},
		"gpus":              {"driver: {process: {gpus: '0'}}", "step defaults notebook service tensorboard"},
		"process env":       {"driver: {process: {env: 'conda:x'}}", "notebook"},
	} {
		for kind, k := range kinds {
			err := k.parse(strings.Replace(k.text, "FIELDS", tc.text, 1))
			has := strings.Contains(" "+tc.kinds+" ", " "+kind+" ")
			name := strings.TrimPrefix(field, "process ")
			if has && err != nil {
				t.Errorf("%s of a %s: %v", field, kind, err)
			}
			if !has && (err == nil || !strings.Contains(err.Error(), "not found in type") || !(strings.Contains(err.Error(), fmt.Sprintf("field %s ", name)) || strings.Contains(err.Error(), "field options "))) {
				t.Errorf("%s of a %s: err = %v, want it refused as unknown", field, kind, err)
			}
		}
	}
}
