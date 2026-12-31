package projectfiles

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/storage"
)

// Also of a run that stored nothing.
func TestDeleteRunRemovesItsWorkspaces(t *testing.T) {
	outputDir := t.TempDir()
	work := objectkey.WorkRoot(outputDir)
	runDir := objectkey.StepWorkspace(work, "proj-a", "run-1", "train")
	otherDir := objectkey.StepWorkspace(work, "proj-a", "run-2", "train")
	for _, d := range []string{runDir, otherDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := New(storage.NewMemStore(), outputDir)
	if err := files.DeleteRun(t.Context(), "proj-a", "run-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(runDir)); !os.IsNotExist(err) {
		t.Fatalf("workspace should be removed, err=%v", err)
	}
	if _, err := os.Stat(otherDir); err != nil {
		t.Fatalf("another run's workspace should survive: %v", err)
	}
	// Idempotent: removing an already-gone workspace is not an error.
	if err := files.DeleteRun(t.Context(), "proj-a", "run-1"); err != nil {
		t.Fatalf("second delete should be a no-op, got: %v", err)
	}
}

func TestDeleteRemovesOnlyThatRunsKeys(t *testing.T) {
	ctx := context.Background()
	ms := storage.NewMemStore()
	keep := []string{
		objectkey.Artifact("proj-a", "run-2", "step", "artifact") + "/file.txt",
		objectkey.Artifact("proj-b", "run-1", "step", "artifact") + "/file.txt",
	}
	gone := objectkey.Artifact("proj-a", "run-1", "step", "artifact") + "/file.txt"
	for _, k := range append([]string{gone}, keep...) {
		if err := ms.Put(ctx, k, strings.NewReader("a"), -1); err != nil {
			t.Fatal(err)
		}
	}
	outputDir := t.TempDir()
	cached := objectkey.LocalPath(objectkey.CacheRoot(outputDir), objectkey.Artifact("proj-a", "run-1", "step", "artifact"))
	if err := os.MkdirAll(cached, 0o755); err != nil {
		t.Fatal(err)
	}
	if found, err := New(ms, outputDir).Delete(ctx, objectkey.Run("proj-a", "run-1")); err != nil || !found {
		t.Fatalf("Delete = %v, %v", found, err)
	}
	if _, err := os.Stat(cached); !os.IsNotExist(err) {
		t.Fatalf("the staged copy should be gone, err=%v", err)
	}
	if found, err := New(ms, outputDir).Delete(ctx, objectkey.Run("proj-a", "run-1")); err != nil || found {
		t.Fatalf("second Delete = %v, %v; want nothing found", found, err)
	}
	if _, err := ms.Get(ctx, gone); err == nil {
		t.Fatal("run-1's artifact should be gone")
	}
	for _, k := range keep {
		if _, err := ms.Get(ctx, k); err != nil {
			t.Fatalf("%s should be untouched: %v", k, err)
		}
	}
}

// Project delete removes everything under projects/<p>/ — every upload's
// files, including those of a request that never wrote its row — and the
// project's work and cache directories, and leaves another project alone.
func TestDeleteProject(t *testing.T) {
	ctx := context.Background()
	store := storage.NewMemStore()
	for _, key := range []string{
		objectkey.Upload("proj-a", "u1") + "weights.bin",
		objectkey.Upload("proj-a", "orphan") + "dir/w.bin",
		objectkey.Snapshot("proj-a", "snap-1") + "main.py",
		objectkey.Artifact("proj-a", "run-1", "train", "model") + "/w.bin",
		objectkey.Upload("proj-ab", "u2") + "weights.bin",
	} {
		if err := store.Put(ctx, key, strings.NewReader("x"), -1); err != nil {
			t.Fatal(err)
		}
	}
	outputDir := t.TempDir()
	var kept []string
	for _, root := range []string{objectkey.WorkRoot(outputDir), objectkey.CacheRoot(outputDir), objectkey.PreparedRoot(outputDir)} {
		for _, p := range []string{"proj-a", "proj-ab"} {
			dir := objectkey.LocalPath(root, objectkey.Run(p, "run-1"))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if p == "proj-ab" {
				kept = append(kept, dir)
			}
		}
	}

	if err := New(store, outputDir).DeleteProject(ctx, "proj-a"); err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if objs, err := store.List(ctx, objectkey.Project("proj-a"), ""); err != nil || len(objs) != 0 {
		t.Fatalf("proj-a objects after cleanup = %#v, %v", objs, err)
	}
	if objs, err := store.List(ctx, objectkey.Project("proj-ab"), ""); err != nil || len(objs) != 1 {
		t.Fatalf("proj-ab objects after cleanup = %#v, %v; want untouched", objs, err)
	}
	for _, root := range []string{objectkey.WorkRoot(outputDir), objectkey.CacheRoot(outputDir), objectkey.PreparedRoot(outputDir)} {
		if _, err := os.Stat(objectkey.LocalPath(root, objectkey.Project("proj-a"))); !os.IsNotExist(err) {
			t.Fatalf("proj-a directory under %s survived: %v", root, err)
		}
	}
	for _, dir := range kept {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("another project's directory %s removed: %v", dir, err)
		}
	}
}
