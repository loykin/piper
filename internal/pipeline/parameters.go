package pipeline

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"
)

// Parameter declares what a run may give a parameter. It has no default: the
// steps' params are the only ones.
type Parameter struct {
	Description string   `yaml:"description,omitempty"`
	Type        string   `yaml:"type,omitempty"` // string, integer, number or boolean; empty takes any
	Min         *float64 `yaml:"min,omitempty"`
	Max         *float64 `yaml:"max,omitempty"`
	Choices     []any    `yaml:"choices,omitempty"`
}

func (d Parameter) validate() error {
	switch d.Type {
	case "", "string", "integer", "number", "boolean":
	default:
		return fmt.Errorf("type must be string, integer, number or boolean, got %q", d.Type)
	}
	if (d.Min != nil || d.Max != nil) && d.Type != "integer" && d.Type != "number" {
		return fmt.Errorf("min and max need type integer or number")
	}
	if d.Min != nil && d.Max != nil && !(*d.Min <= *d.Max) {
		return fmt.Errorf("min %v is greater than max %v", *d.Min, *d.Max)
	}
	limits := d
	limits.Choices = nil
	for _, choice := range d.Choices {
		if _, number := asNumber(choice); !number {
			switch choice.(type) {
			case string, bool:
			default:
				return fmt.Errorf("choice %s must be a string, number or boolean", shown(choice))
			}
		}
		if problem := limits.problem(choice); problem != "" {
			return fmt.Errorf("choice %s: %s", shown(choice), problem)
		}
	}
	return nil
}

// problem says why value is not one the declaration takes; "" when it is.
func (d Parameter) problem(value any) string {
	number, isNumber := asNumber(value)
	ok := true
	switch d.Type {
	case "string":
		_, ok = value.(string)
	case "boolean":
		_, ok = value.(bool)
	case "number":
		ok = isNumber
	case "integer":
		ok = isNumber && number == math.Trunc(number)
	}
	switch {
	case !ok:
		return fmt.Sprintf("must be of type %s, got %s", d.Type, shown(value))
	case d.Min != nil && !(number >= *d.Min):
		return fmt.Sprintf("must be at least %v, got %s", *d.Min, shown(value))
	case d.Max != nil && !(number <= *d.Max):
		return fmt.Sprintf("must be at most %v, got %s", *d.Max, shown(value))
	case len(d.Choices) == 0:
		return ""
	}
	choices := make([]string, len(d.Choices))
	for i, choice := range d.Choices {
		if same(choice, value) {
			return ""
		}
		choices[i] = shown(choice)
	}
	return fmt.Sprintf("must be one of %s, got %s", strings.Join(choices, ", "), shown(value))
}

// asNumber reads a number as YAML and JSON decode it.
func asNumber(value any) (float64, bool) {
	v := reflect.ValueOf(value)
	switch {
	case !v.IsValid():
		return 0, false
	case v.CanInt():
		return float64(v.Int()), true
	case v.CanUint():
		return float64(v.Uint()), true
	case v.CanFloat():
		return v.Float(), true
	}
	return 0, false
}

// same compares by type too: 3 is 3.0 but not "3".
func same(a, b any) bool {
	_, numberA := asNumber(a)
	_, numberB := asNumber(b)
	if numberA && numberB {
		return shown(a) == shown(b) // as float64 two large integers can be one
	}
	return reflect.DeepEqual(a, b)
}

func shown(value any) string {
	b, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(b)
}

// validateParameters checks the declarations, and that every value the steps
// give a declared parameter is one a run could give it.
func (p *Pipeline) validateParameters() error {
	for _, name := range sortedKeys(p.Spec.Parameters) {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("parameters: a name is required")
		}
		if err := p.Spec.Parameters[name].validate(); err != nil {
			return fmt.Errorf("parameters.%s: %w", name, err)
		}
	}
	for _, step := range p.Spec.Steps {
		for _, name := range sortedKeys(step.Params) {
			if declared, ok := p.Spec.Parameters[name]; ok {
				if problem := declared.problem(step.Params[name]); problem != "" {
					return fmt.Errorf("step %q params.%s %s", step.Name, name, problem)
				}
			}
		}
	}
	return nil
}

// ParamProblems says what is wrong with the values a run gives, one text per
// parameter in name order. A pipeline that declares parameters also refuses a
// name that is neither declared nor in a step's params; one that declares none
// takes everything, because a command may read a name no step lists.
func (p *Pipeline) ParamProblems(params map[string]any) []string {
	if len(p.Spec.Parameters) == 0 {
		return nil
	}
	unknown := map[string]bool{}
	for _, name := range p.UnknownParams(params) {
		unknown[name] = true
	}
	var problems []string
	for _, name := range sortedKeys(params) {
		if declared, ok := p.Spec.Parameters[name]; ok {
			if problem := declared.problem(params[name]); problem != "" {
				problems = append(problems, name+" "+problem)
			}
		} else if unknown[name] {
			problems = append(problems, name+" is not a parameter of this pipeline")
		}
	}
	return problems
}

// UnknownParams returns, in name order, the names in params that the pipeline
// neither declares nor gives a step. A command may still read one.
func (p *Pipeline) UnknownParams(params map[string]any) []string {
	known := map[string]bool{}
	for name := range p.Spec.Parameters {
		known[name] = true
	}
	for _, step := range p.Spec.Steps {
		for name := range step.Params {
			known[name] = true
		}
	}
	var unknown []string
	for _, name := range sortedKeys(params) {
		if !known[name] {
			unknown = append(unknown, name)
		}
	}
	return unknown
}

// ValidateParams is ParamProblems as the error of one run's request.
func (p *Pipeline) ValidateParams(params map[string]any) error {
	return ParamError(p.ParamProblems(params))
}

// ParamError makes the caller's error of problems; nil without any.
func ParamError(problems []string) error {
	if len(problems) == 0 {
		return nil
	}
	return InvalidRunInput(fmt.Errorf("parameters: %s", strings.Join(problems, "; ")))
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
