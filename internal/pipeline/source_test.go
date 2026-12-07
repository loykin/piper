package pipeline

import (
	"strings"
	"testing"
)

// Step sources are git or local only: raw locations (s3/http URLs, a
// snapshot prefix) are not user input (design: project-isolation §2.2).
func TestParseRejectsRemovedSourceFieldsAndValues(t *testing.T) {
	base := "apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: p\nspec:\n  steps:\n    - name: s\n      run:\n        command: [echo, hi]\n"
	cases := map[string]string{
		"        snapshot_prefix: snapshots/x/\n":        "snapshot_prefix",
		"        url: https://example.com/train.py\n":    "url",
		"        source: s3\n        path: train.py\n":   "run.source must be git or local",
		"        source: http\n        path: train.py\n": "run.source must be git or local",
		"        source: https\n        path: a.py\n":    "run.source must be git or local",
	}
	for run, want := range cases {
		_, err := Parse([]byte(base + run))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want containing %q", run, err, want)
		}
	}
	for _, run := range []string{"", "        source: local\n", "        source: git\n        repo: https://example.com/r.git\n"} {
		if _, err := Parse([]byte(base + run)); err != nil {
			t.Errorf("%q: unexpected error %v", run, err)
		}
	}
}

func TestUsesSnapshot(t *testing.T) {
	cases := []struct {
		run  Run
		want bool
	}{
		{Run{Command: []string{"echo"}}, false},
		{Run{Path: "train.py"}, true},
		{Run{Source: "local", Path: "train.py"}, true},
		{Run{Source: "local"}, false},
		{Run{Source: "git", Repo: "r", Path: "train.py"}, false},
	}
	for _, c := range cases {
		pl := &Pipeline{Spec: PipelineSpec{Steps: []Step{{Name: "a", Run: Run{Command: []string{"true"}}}, {Name: "b", Run: c.run}}}}
		if got := UsesSnapshot(pl); got != c.want {
			t.Errorf("UsesSnapshot(%+v) = %v, want %v", c.run, got, c.want)
		}
	}
}
