package pipeline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/manifest"
)

const validYAML = `
apiVersion: piper/v1
kind: Pipeline
metadata:
  name: test-pipeline
spec:
  steps:
    - name: step-a
      run:
        command: [echo, hello]
    - name: step-b
      depends_on: [step-a]
      run:
        command: [echo, world]
`

func TestParse_valid(t *testing.T) {
	p, err := Parse([]byte(validYAML))
	if err != nil {
		t.Fatal(err)
	}
	if p.Metadata.Name != "test-pipeline" {
		t.Errorf("name: got %q", p.Metadata.Name)
	}
	if len(p.Spec.Steps) != 2 {
		t.Errorf("want 2 steps, got %d", len(p.Spec.Steps))
	}
	if p.Spec.Steps[1].DependsOn[0] != "step-a" {
		t.Errorf("depends_on not parsed")
	}
}

func TestMarshalAddsCanonicalEnvelopeToInProcessPipeline(t *testing.T) {
	pl := &Pipeline{Metadata: manifest.ObjectMeta{Name: "demo"}}
	b, err := Marshal(pl)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "apiVersion: piper/v1") || !strings.Contains(string(b), "kind: Pipeline") {
		t.Fatalf("Marshal() omitted canonical envelope:\n%s", b)
	}
}

func TestParseRejectsIncompleteK8sDriver(t *testing.T) {
	_, err := Parse([]byte(`
apiVersion: piper/v1
kind: Pipeline
metadata:
  name: invalid
spec:
  steps:
    - name: step
      driver:
        placement: {runtime: k8s}
        k8s: {image: alpine}
      run:
        command: [echo, ok]
`))
	if err == nil {
		t.Fatal("expected missing k8s namespace error")
	}
}

func TestParse_invalidYAML(t *testing.T) {
	_, err := Parse([]byte("not: valid: yaml: ["))
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestParseRuntimeSpecificImages(t *testing.T) {
	p, err := Parse([]byte(`
apiVersion: piper/v1
kind: Pipeline
metadata:
  name: runtime-images
spec:
  defaults:
    driver:
      docker:
        image: docker:latest
      k8s:
        image: k8s:latest
  steps:
    - name: run
      run:
        command: [echo, ok]
`))
	if err != nil {
		t.Fatal(err)
	}
	driver := p.Spec.Defaults.Driver
	if driver.Docker == nil || driver.Docker.Image != "docker:latest" {
		t.Fatalf("docker image not parsed: %#v", driver.Docker)
	}
	if driver.K8s == nil || driver.K8s.Image != "k8s:latest" {
		t.Fatalf("k8s image not parsed: %#v", driver.K8s)
	}
}

func TestParseRejectsLegacyCommonImage(t *testing.T) {
	_, err := Parse([]byte(`
apiVersion: piper/v1
kind: Pipeline
metadata:
  name: legacy-image
spec:
  defaults:
    driver:
      image: alpine:3.20
  steps:
    - name: run
      run:
        command: [echo, ok]
`))
	if err == nil {
		t.Fatal("expected driver.image to be rejected")
	}
}

func TestParse_missingName(t *testing.T) {
	yaml := `
apiVersion: piper/v1
kind: Pipeline
metadata:
  name: ""
spec:
  steps:
    - name: a
      run:
        command: [echo]
`
	_, err := Parse([]byte(yaml))
	if err == nil {
		t.Fatal("expected name required error")
	}
}

func TestParse_noSteps(t *testing.T) {
	yaml := `
apiVersion: piper/v1
kind: Pipeline
metadata:
  name: empty
spec:
  steps: []
`
	_, err := Parse([]byte(yaml))
	if err == nil {
		t.Fatal("expected steps required error")
	}
}

func TestParse_duplicateStepName(t *testing.T) {
	yaml := `
apiVersion: piper/v1
kind: Pipeline
metadata:
  name: dup
spec:
  steps:
    - name: a
      run:
    - name: a
      run:
`
	_, err := Parse([]byte(yaml))
	if err == nil {
		t.Fatal("expected duplicate step error")
	}
}

func TestParse_unknownDependency(t *testing.T) {
	yaml := `
apiVersion: piper/v1
kind: Pipeline
metadata:
  name: bad-dep
spec:
  steps:
    - name: a
      depends_on: [no-such-step]
      run:
`
	_, err := Parse([]byte(yaml))
	if err == nil {
		t.Fatal("expected unknown dep error")
	}
}

func TestParse_emptyPrepareCommand(t *testing.T) {
	yaml := `
apiVersion: piper/v1
kind: Pipeline
metadata:
  name: bad-prepare
spec:
  steps:
    - name: train
      run:
        prepare:
          - []
        command: [echo, train]
`
	_, err := Parse([]byte(yaml))
	if err == nil {
		t.Fatal("expected empty prepare command error")
	}
}

func TestParse_emptyStepName(t *testing.T) {
	yaml := `
apiVersion: piper/v1
kind: Pipeline
metadata:
  name: p
spec:
  steps:
    - name: ""
      run:
`
	_, err := Parse([]byte(yaml))
	if err == nil {
		t.Fatal("expected step name required error")
	}
}

func TestParseRejectsWorkspacePathTraversal(t *testing.T) {
	for _, body := range []string{
		`name: ../escape
      run: {type: command, command: [echo]}`,
		`name: safe
      run: {type: python, path: ../secret.py}`,
		`name: safe
      run: {type: command, command: [echo]}
      outputs: [{name: model, path: ../../secret}]`,
		`name: safe
      run: {type: command, command: [echo]}
      outputs: [{name: ../model, path: model.bin}]`,
	} {
		yaml := "metadata:\n  name: unsafe\nspec:\n  steps:\n    - " + body + "\n"
		if _, err := Parse([]byte(yaml)); err == nil {
			t.Fatalf("Parse accepted unsafe pipeline:\n%s", yaml)
		}
	}
}

func TestParseRejectsIncompleteArtifacts(t *testing.T) {
	for _, body := range []string{
		"outputs: [{name: model}]",
		"outputs: [{path: model.bin}]",
		"inputs: [{name: model}]",
		"inputs: [{name: model, from: missing/model}]",
	} {
		yaml := `metadata:
  name: invalid-artifact
spec:
  steps:
    - name: safe
      run: {type: command, command: [echo]}
      ` + body + "\n"
		if _, err := Parse([]byte(yaml)); err == nil {
			t.Fatalf("Parse accepted incomplete artifact:\n%s", yaml)
		}
	}
}

func TestParseFile_valid(t *testing.T) {
	f := filepath.Join(t.TempDir(), "pipe.yaml")
	if err := os.WriteFile(f, []byte(validYAML), 0644); err != nil {
		t.Fatal(err)
	}
	p, err := ParseFile(f)
	if err != nil {
		t.Fatal(err)
	}
	if p.Metadata.Name != "test-pipeline" {
		t.Errorf("name mismatch")
	}
}

func TestParseFile_notFound(t *testing.T) {
	_, err := ParseFile("/no/such/file.yaml")
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestExamplePipelines(t *testing.T) {
	files, err := filepath.Glob("../../examples/*/pipeline.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no example pipeline files found")
	}
	for _, f := range files {
		f := f
		t.Run(filepath.Dir(f), func(t *testing.T) {
			if _, err := ParseFile(f); err != nil {
				t.Errorf("ParseFile(%q): %v", f, err)
			}
		})
	}
}

// The docker options only the notebook docker driver applies are not part of
// a step's (or the pipeline defaults') driver.docker block, so strict
// decoding rejects them instead of silently ignoring them.
func TestParseRejectsNotebookOnlyDockerFields(t *testing.T) {
	step := func(docker string) string {
		return `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: p
spec:
  steps:
    - name: train
      run:
        command: [echo, hi]
      driver:
        docker:
          image: python:3.12
` + docker
	}
	if _, err := Parse([]byte(step(""))); err != nil {
		t.Fatalf("common docker fields: %v", err)
	}
	for _, field := range []string{
		"          volumes: [datasets]\n",
		"          read_only: true\n",
		"          user: \"1000\"\n",
		"          tmpfs: [/tmp]\n",
		"          network_mode: host\n",
	} {
		if _, err := Parse([]byte(step(field))); err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("step driver.docker with %q: err = %v, want an unknown-field error", strings.TrimSpace(field), err)
		}
	}
	defaults := `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: p
spec:
  defaults:
    driver:
      docker:
        image: python:3.12
        volumes: [datasets]
  steps:
    - name: train
      run:
        command: [echo, hi]
`
	if _, err := Parse([]byte(defaults)); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("defaults driver.docker.volumes: err = %v, want an unknown-field error", err)
	}
}
