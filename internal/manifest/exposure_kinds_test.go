package manifest_test

import (
	"strings"
	"testing"

	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/tensorboard"
)

// Steps, notebooks and TensorBoards share DriverK8sSpec with services but Piper
// exposes none of them, so the exposure templates are errors there, not ignored.
func TestExposureTemplatesAreOnlyForAModelService(t *testing.T) {
	parsePipeline := func(text string) error { _, err := pipeline.Parse([]byte(text)); return err }
	parseNotebook := func(text string) error { _, err := notebook.Parse([]byte(text)); return err }
	parseTensorBoard := func(text string) error { _, err := tensorboard.Parse([]byte(text)); return err }
	const head = "apiVersion: piper/v1\nmetadata: {name: x}\n"
	for name, tc := range map[string]struct {
		parse func(string) error
		text  string
	}{
		"step": {parsePipeline, head + "kind: Pipeline\nspec: {steps: [{name: a, run: {command: [x]}, driver: {k8s: {TEMPLATE}}}]}"},
		"defaults a step overrides": {parsePipeline, head + "kind: Pipeline\nspec: {defaults: {driver: {k8s: {TEMPLATE}}}, " +
			"steps: [{name: a, run: {command: [x]}, driver: {k8s: {image: i}}}]}"},
		"tensorboard": {parseTensorBoard, head + "kind: TensorBoard\nspec: {logs: {from_artifact: {pipeline: p, step: s, artifact: a, run: r}}, run: {command: [x]}, driver: {k8s: {TEMPLATE}}}"},
		"notebook":    {parseNotebook, head + "kind: Notebook\nspec: {driver: {k8s: {TEMPLATE}}}"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := tc.parse(strings.Replace(tc.text, "TEMPLATE", "image: i", 1)); err != nil {
				t.Fatalf("without a template: %v", err)
			}
			for _, field := range []string{"service_template", "ingress_template"} {
				err := tc.parse(strings.Replace(tc.text, "TEMPLATE", field+": {}", 1))
				if err == nil || !strings.Contains(err.Error(), field+" is only for a ModelService") {
					t.Fatalf("%s: err = %v, want it refused", field, err)
				}
			}
		})
	}
}
