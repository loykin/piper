package notebook

import (
	"strings"
	"testing"
)

func TestParseRejectsUnknownAndWrongKind(t *testing.T) {
	base := `apiVersion: piper/v1
kind: Notebook
metadata:
  name: demo
spec:
  driver: {}
`
	if _, err := Parse([]byte(base)); err != nil {
		t.Fatalf("canonical manifest: %v", err)
	}
	if _, err := Parse([]byte(strings.Replace(base, "driver: {}", "driver: {}\n  typo: true", 1))); err == nil {
		t.Fatal("unknown field was accepted")
	}
	if _, err := Parse([]byte(strings.Replace(base, "kind: Notebook", "kind: NotebookServer", 1))); err == nil {
		t.Fatal("legacy NotebookServer kind was accepted")
	}
}

func TestParseAcceptsNotebookDockerOptions(t *testing.T) {
	src := `apiVersion: piper/v1
kind: Notebook
metadata:
  name: demo
spec:
  volume:
    size: 1Gi
  driver:
    placement:
      runtime: docker
    docker:
      image: jupyter/base-notebook
      cpus: "2"
      volumes: [datasets]
      read_only: true
      user: "1000"
      tmpfs: [/tmp]
      network_mode: host
`
	nb, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	d := nb.Spec.Driver.Docker
	if d.Image != "jupyter/base-notebook" || d.CPUs != "2" || len(d.Volumes) != 1 || !d.ReadOnly || d.User != "1000" || len(d.Tmpfs) != 1 || d.NetworkMode != "host" {
		t.Fatalf("docker spec = %+v", d)
	}
	if _, err := Parse([]byte(strings.Replace(src, "network_mode: host", "network_mode: host\n      typo: true", 1))); err == nil {
		t.Fatal("unknown field in a notebook driver.docker block was accepted")
	}
}
