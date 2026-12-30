package run

import (
	"encoding/json"
	"testing"
)

func TestExperimentStepInputs(t *testing.T) {
	r := &Run{Experiment: "search", PipelineYAML: `apiVersion: piper/v1
kind: Pipeline
metadata: {name: sample}
spec:
  steps:
    - name: fit
      params: {rate: 1, epochs: 7}
      run: {command: [echo, fit]}
    - name: score
      params: {rate: 2}
      run: {command: [echo, score]}
    - name: report
      run: {command: [echo, report]}
`}
	initial := NewRunResponse(r).StepInputs
	if initial["fit"].Effective["rate"] != 1 || initial["score"].Effective["rate"] != 2 || initial["report"].Effective == nil {
		t.Fatalf("defaults: %#v", initial)
	}
	r.ParamsJSON = `{"rate":0,"opts":[false,null]}`
	inputs := NewRunResponses([]*Run{r})[0].StepInputs
	if inputs["fit"].Defaults["rate"] != 1 || inputs["fit"].Effective["epochs"] != 7 || inputs["score"].Defaults["rate"] != 2 {
		t.Fatalf("lost defaults: %#v", inputs)
	}
	for _, name := range []string{"fit", "score", "report"} {
		v := inputs[name].Effective
		opts, _ := json.Marshal(v["opts"])
		if v["rate"] != float64(0) || string(opts) != "[false,null]" {
			t.Fatalf("%s: %#v", name, v)
		}
	}
	r.Experiment = ""
	if NewRunResponse(r).StepInputs != nil {
		t.Fatal("unexpected projection for ordinary run")
	}
	r.Experiment = "search"
	r.ParamsJSON = "{"
	if NewRunResponse(r).StepInputs != nil {
		t.Fatal("malformed overrides treated as defaults")
	}
	r.ParamsJSON = ""
	r.PipelineYAML = "invalid"
	if NewRunResponse(r).StepInputs != nil {
		t.Fatal("invalid snapshot treated as available")
	}
}
