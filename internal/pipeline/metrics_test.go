package pipeline

import (
	"slices"
	"strings"
	"testing"
)

func TestMetricDeclarations(t *testing.T) {
	parse := func(metrics string) (*Pipeline, error) {
		return Parse([]byte("apiVersion: piper/v1\nkind: Pipeline\nmetadata: {name: m}\nspec:\n  metrics: " + metrics +
			"\n  steps: [{name: a, run: {command: [echo]}}]\n"))
	}
	pl, err := parse(`[{name: recall, label: 재현율, description: Found of all., unit: percent, goal: highest}, {name: a/loss, goal: lowest}, {name: count, unit: 건}]`)
	if err != nil {
		t.Fatal(err)
	}
	want := []Metric{
		{Name: "recall", Label: "재현율", Description: "Found of all.", Unit: "percent", Goal: GoalHighest},
		{Name: "a/loss", Goal: GoalLowest}, {Name: "count", Unit: "건"},
	}
	if !slices.Equal(pl.Spec.Metrics, want) {
		t.Errorf("metrics = %+v", pl.Spec.Metrics)
	}
	for metrics, problem := range map[string]string{
		`[{label: x}]`:                "metrics[0].name is required",
		`[{name: a}, {name: a}]`:      "declared twice",
		`[{name: a, goal: best}]`:     "goal must be lowest or highest",
		`[{name: a, units: percent}]`: "units",
		`{recall: {unit: percent}}`:   "[]pipeline.Metric",
	} {
		if _, err := parse(metrics); err == nil || !strings.Contains(err.Error(), problem) {
			t.Errorf("%s: %v; want %q", metrics, err, problem)
		}
	}
}
