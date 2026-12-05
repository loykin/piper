package store

import (
	"context"
	"testing"

	"github.com/loykin/piper/internal/store/repotest"
	"github.com/loykin/piper/pkg/project"
)

func TestNotebookRepo_SetRuntime(t *testing.T) {
	ctx := context.Background()
	repos, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })

	const projectID = "notebook-runtime"
	if err := repos.Project.Create(ctx, &project.Project{ID: projectID, Name: projectID}); err != nil {
		t.Fatal(err)
	}
	repotest.NotebookRuntimeSuite(t, repos.Notebook, projectID)
}

func TestNotebookRepo_ApplyStatusReport(t *testing.T) {
	ctx := context.Background()
	repos, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })

	const projectID = "notebook-report"
	if err := repos.Project.Create(ctx, &project.Project{ID: projectID, Name: projectID}); err != nil {
		t.Fatal(err)
	}
	repotest.NotebookStatusReportSuite(t, repos.Notebook, projectID)
}

func TestNotebookVolumeRepo_ColumnWrites(t *testing.T) {
	ctx := context.Background()
	repos, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })

	const projectID = "notebook-volume"
	if err := repos.Project.Create(ctx, &project.Project{ID: projectID, Name: projectID}); err != nil {
		t.Fatal(err)
	}
	repotest.NotebookVolumeColumnsSuite(t, repos.NotebookVolume, projectID)
}
