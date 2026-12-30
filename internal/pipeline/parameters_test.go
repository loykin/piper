package pipeline

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func declaredYAML(parameters, params string) []byte {
	return []byte(`apiVersion: piper/v1
kind: Pipeline
metadata: {name: declared}
spec:
  parameters: ` + parameters + `
  steps:
    - name: train
      run: {command: [echo]}
      params: ` + params + "\n")
}

func TestParameterDeclarations(t *testing.T) {
	for _, tc := range []struct{ parameters, params, want string }{
		{`{lr: {description: Step size, type: number, min: 0, max: 1}, opt: {choices: [adam, 3, true]}}`, `{lr: 1, opt: 3.0, other: x}`, ""},
		{`{n: {type: integer}}`, `{n: 3.0}`, ""},
		{`{unused: {type: string}}`, `{}`, ""},
		{`{lr: {type: float}}`, `{}`, "parameters.lr: type must be"},
		{`{lr: {min: 0}}`, `{}`, "need type integer or number"},
		{`{lr: {type: number, min: 2, max: 1}}`, `{}`, "min 2 is greater than max 1"},
		{`{lr: {type: number, max: 1, choices: [0.5, 2]}}`, `{}`, "choice 2: must be at most 1"},
		{`{lr: {choices: [[1]]}}`, `{}`, "must be a string, number or boolean"},
		{`{lr: {default: 1}}`, `{}`, "field default not found"},
		{`{lr: {type: number, max: 1}}`, `{lr: 5}`, `step "train" params.lr must be at most 1, got 5`},
		{`{lr: {type: number}}`, `{lr: "0.1"}`, `must be of type number, got "0.1"`},
	} {
		_, err := Parse(declaredYAML(tc.parameters, tc.params))
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s with %s = %v, want %q", tc.parameters, tc.params, err, tc.want)
		}
	}
}

func TestParamProblems(t *testing.T) {
	pl, err := Parse(declaredYAML(`{lr: {type: number, min: 0, max: 1}, n: {type: integer}, opt: {type: string, choices: [adam, "3"]}, on: {type: boolean}}`, `{lr: 0.1, plain: 1}`))
	if err != nil {
		t.Fatal(err)
	}
	for body, want := range map[string][]string{
		`{"lr":0,"n":2.0,"opt":"3","on":false,"plain":"anything"}`: nil,
		`{"lr":2,"n":1.5,"opt":3,"on":"yes","Lr":1}`: {
			"Lr is not a parameter of this pipeline",
			"lr must be at most 1, got 2",
			"n must be of type integer, got 1.5",
			`on must be of type boolean, got "yes"`,
			"opt must be of type string, got 3",
		},
		`{"lr":null,"opt":"sgd"}`: {"lr must be of type number, got null", `opt must be one of "adam", "3", got "sgd"`},
	} {
		var params map[string]any
		if err := json.Unmarshal([]byte(body), &params); err != nil {
			t.Fatal(err)
		}
		if got := pl.ParamProblems(params); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %q, want %q", body, got, want)
		}
		if err := pl.ValidateParams(params); (err != nil) != (want != nil) || err != nil && !errors.Is(err, ErrInvalidRunInput) {
			t.Errorf("%s: ValidateParams = %v", body, err)
		}
	}
	plain, err := Parse(declaredYAML(`{}`, `{lr: 0.1}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := plain.ParamProblems(map[string]any{"any": 1}); got != nil {
		t.Errorf("a pipeline without declarations refuses %q", got)
	}
}
