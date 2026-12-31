package run

import (
	"slices"
	"testing"

	"github.com/loykin/piper/internal/pipeline"
)

func TestMetricDefinitionsOfSeveralRuns(t *testing.T) {
	yaml := func(metrics string) string {
		return "apiVersion: piper/v1\nkind: Pipeline\nmetadata: {name: m}\nspec:\n  metrics: " + metrics + "\n  steps: [{name: a, run: {command: [echo]}}]\n"
	}
	newest := &Run{PipelineYAML: yaml("[{name: b, unit: percent}]")}
	got := MetricDefinitions([]*Run{newest, {PipelineYAML: "not: [readable"}, {PipelineYAML: yaml("[{name: a}, {name: b, unit: ms}]")}})
	if want := []pipeline.Metric{{Name: "b", Unit: "percent"}, {Name: "a"}}; !slices.Equal(got, want) {
		t.Errorf("definitions = %+v, want %+v", got, want)
	}
	if got := NewRunResponse(newest).MetricDefinitions; !slices.Equal(got, []pipeline.Metric{{Name: "b", Unit: "percent"}}) {
		t.Errorf("of a run outside an experiment = %+v", got)
	}
}
