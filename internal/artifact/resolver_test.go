package artifact_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/artifact"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/storage"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/upload"
)

type fixture struct {
	repos *execstore.Repos
	store storage.Store
}

func newFixture(t *testing.T, st storage.Store) fixture {
	t.Helper()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	ctx := context.Background()
	for _, id := range []string{"proj-a", "proj-b"} {
		if err := repos.Project.Create(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	return fixture{repos: repos, store: st}
}

func (f fixture) run(t *testing.T, projectID, id string) {
	t.Helper()
	if err := f.repos.Run.Create(context.Background(), &run.Run{ID: id, ProjectID: projectID, PipelineName: "train", Status: run.StatusSuccess, StartedAt: time.Now().UTC(), PipelineYAML: "x", ParamsJSON: "{}"}); err != nil {
		t.Fatal(err)
	}
}

func (f fixture) put(t *testing.T, key, content string) {
	t.Helper()
	if err := f.store.Put(context.Background(), key, strings.NewReader(content), -1); err != nil {
		t.Fatal(err)
	}
}

func (f fixture) resolver() *artifact.Resolver {
	return artifact.NewResolver(f.repos.Run, f.repos.Upload, f.store)
}

func fromArtifact(runRef string) serving.ModelRef {
	return serving.ModelRef{FromArtifact: &serving.ArtifactRef{Pipeline: "train", Step: "fit", Artifact: "model", Run: runRef}}
}

func TestResolveArtifactLatestAndExplicit(t *testing.T) {
	f := newFixture(t, storage.NewMemStore())
	f.run(t, "proj-a", "run-1")
	f.put(t, objectkey.Artifact("proj-a", "run-1", "fit", "model")+"/weights.bin", "w")
	r := f.resolver()
	for _, ref := range []string{"latest", "", "run-1"} {
		m, err := r.Resolve(context.Background(), "proj-a", fromArtifact(ref))
		if err != nil || m.RunID != "run-1" || m.Key != objectkey.Artifact("proj-a", "run-1", "fit", "model") {
			t.Fatalf("Resolve(run=%q) = %+v, %v", ref, m, err)
		}
	}
}

// A8: an explicit run id of another project is not found, even though its
// objects exist.
func TestResolveArtifactOfAnotherProjectIsNotFound(t *testing.T) {
	f := newFixture(t, storage.NewMemStore())
	f.run(t, "proj-b", "run-b")
	f.put(t, objectkey.Artifact("proj-b", "run-b", "fit", "model")+"/weights.bin", "w")
	// Even an object at proj-a's key for run-b is not enough: the run row
	// must be in proj-a.
	f.put(t, objectkey.Artifact("proj-a", "run-b", "fit", "model")+"/weights.bin", "w")
	_, err := f.resolver().Resolve(context.Background(), "proj-a", fromArtifact("run-b"))
	if !errors.Is(err, serving.ErrModelNotFound) || err.Error() != "model train/fit/model of run run-b not found" {
		t.Fatalf("Resolve = %v, want ErrModelNotFound with the run message", err)
	}
}

// A5: a run without objects under the artifact folder is not found. A key
// that merely starts with the artifact name does not count.
func TestResolveArtifactWithoutObjectsIsNotFound(t *testing.T) {
	f := newFixture(t, storage.NewMemStore())
	f.run(t, "proj-a", "run-1")
	f.put(t, objectkey.Artifact("proj-a", "run-1", "fit", "model-v2")+"/weights.bin", "w")
	r := f.resolver()
	_, err := r.Resolve(context.Background(), "proj-a", fromArtifact("run-1"))
	if !errors.Is(err, serving.ErrModelNotFound) || err.Error() != "model train/fit/model of run run-1 not found" {
		t.Fatalf("Resolve = %v", err)
	}
	_, err = r.Resolve(context.Background(), "proj-a", serving.ModelRef{FromArtifact: &serving.ArtifactRef{Pipeline: "other", Step: "fit", Artifact: "model", Run: "latest"}})
	if !errors.Is(err, serving.ErrModelNotFound) {
		t.Fatalf("Resolve(latest of a pipeline without runs) = %v", err)
	}
}

// A from_artifact step or artifact that is not one path-safe name is
// refused before a key is built.
func TestResolveArtifactRejectsUnsafeNames(t *testing.T) {
	f := newFixture(t, storage.NewMemStore())
	f.run(t, "proj-a", "run-1")
	for _, ref := range []*serving.ArtifactRef{{Pipeline: "train", Step: "..", Artifact: "model"}, {Pipeline: "train", Step: "fit", Artifact: "a/b"}} {
		if _, err := f.resolver().Resolve(context.Background(), "proj-a", serving.ModelRef{FromArtifact: ref}); err == nil {
			t.Errorf("Resolve(%+v) = nil error", ref)
		}
	}
}

func TestResolveUpload(t *testing.T) {
	f := newFixture(t, storage.NewMemStore())
	ctx := context.Background()
	if err := f.repos.Upload.Create(ctx, &upload.Upload{ProjectID: "proj-a", ID: "u1", Name: "resnet50", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	r := f.resolver()
	m, err := r.Resolve(ctx, "proj-a", serving.ModelRef{FromUpload: "resnet50"})
	if err != nil || m.RunID != "" || m.Key != objectkey.Upload("proj-a", "u1") {
		t.Fatalf("Resolve = %+v, %v", m, err)
	}
	_, err = r.Resolve(ctx, "proj-b", serving.ModelRef{FromUpload: "resnet50"})
	if !errors.Is(err, serving.ErrModelNotFound) || err.Error() != "upload resnet50 not found" {
		t.Fatalf("Resolve in another project = %v", err)
	}
}
