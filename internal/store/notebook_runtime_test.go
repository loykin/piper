package store_test

import (
	"context"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
	"testing"

	"github.com/loykin/piper/internal/store/repotest"
)

func TestNotebookRepo_SetRuntime(t *testing.T) {
	ctx := context.Background()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })

	const projectID = "notebook-runtime"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.NotebookRuntimeSuite(t, repos.Notebook, projectID)
}

func TestNotebookRepo_ApplyStatusReport(t *testing.T) {
	ctx := context.Background()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })

	const projectID = "notebook-report"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.NotebookStatusReportSuite(t, repos.Notebook, projectID)
}

func TestNotebookVolumeRepo_ColumnWrites(t *testing.T) {
	ctx := context.Background()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })

	const projectID = "notebook-volume"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.NotebookVolumeColumnsSuite(t, repos.NotebookVolume, projectID)
}
