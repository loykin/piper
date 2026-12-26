package pipeline

import (
	"fmt"
	"strings"
	"testing"
)

func TestValidateInputNeedsItsStepToRunBefore(t *testing.T) {
	for _, tc := range []struct {
		name, from string
		midDeps    string
		lastDeps   string
		ok         bool
	}{
		{"direct", "first/data", "", "[first]", true},
		{"through another step", "first/data", "[first]", "[mid]", true},
		{"not connected", "first/data", "", "[mid]", false},
		{"the step itself", "last/data", "", "[first]", false},
		{"in a cycle without it", "first/data", "[last]", "[mid]", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := Parse([]byte(fmt.Sprintf(`apiVersion: piper/v1
kind: Pipeline
metadata: {name: p}
spec:
  steps:
    - {name: last, depends_on: %s, run: {command: [echo]}, inputs: [{name: data, from: %s}]}
    - {name: mid, depends_on: %s, run: {command: [echo]}}
    - {name: first, run: {command: [echo]}}
`, tc.lastDeps, tc.from, orEmpty(tc.midDeps))))
			if err == nil {
				err = p.Validate()
			}
			if tc.ok != (err == nil) {
				t.Fatalf("err = %v, want ok %v", err, tc.ok)
			}
			if !tc.ok && !strings.Contains(err.Error(), "connect them") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func orEmpty(list string) string {
	if list == "" {
		return "[]"
	}
	return list
}
