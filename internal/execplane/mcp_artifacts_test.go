package execplane

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
)

// An artifact is opened by its exact name, inside its run only.
func TestOpenArtifactFile(t *testing.T) {
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	const project, runID = "p", "fit-1"
	for key, text := range map[string]string{
		objectkey.Artifact(project, runID, "train", "out") + "/a/m.json":  "one",
		objectkey.Artifact(project, runID, "train", "out") + "/a/m.json2": "other",
		objectkey.StepLog(project, runID, "train", 1):                     "log",
	} {
		if err := p.store.Put(t.Context(), key, strings.NewReader(text), int64(len(text))); err != nil {
			t.Fatal(err)
		}
	}
	artifacts := &piperArtifacts{p: p}
	file, size, err := artifacts.Open(t.Context(), project, runID, "train", "out/a/m.json")
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := io.ReadAll(file); string(data) != "one" || size != 3 {
		t.Errorf("read %q, size %d", data, size)
	}
	_ = file.Close()
	for _, tc := range [][3]string{
		{runID, "train", "out/a"}, {runID, "train", "out"}, {runID, "train", "out/../out/a/m.json"},
		{runID, "..", "x"}, {"fit-2", "train", "out/a/m.json"}, {runID, "train", ""},
	} {
		if _, _, err := artifacts.Open(t.Context(), project, tc[0], tc[1], tc[2]); !errors.Is(err, run.ErrNotFound) {
			t.Errorf("%v = %v", tc, err)
		}
	}
}
