package store

import (
	"context"
	"testing"

	"github.com/loykin/piper/internal/store/repotest"
	"github.com/loykin/piper/pkg/notebook"
)

// recordNotebookRun creates a running notebook and ends its run, which writes
// one notebook_history row.
func recordNotebookRun(t *testing.T, repos *ExecutionRepos, projectID, name string) {
	t.Helper()
	ctx := context.Background()
	if err := repos.Notebook.Create(ctx, &notebook.NotebookServer{ProjectID: projectID, Name: name, Status: notebook.StatusRunning}); err != nil {
		t.Fatal(err)
	}
	if finished, err := repos.Notebook.FinishRun(ctx, projectID, name, notebook.StatusStopped, ""); err != nil || !finished {
		t.Fatalf("FinishRun = %v, %v; want the run ended", finished, err)
	}
}

func TestNotebookRepo_Runs(t *testing.T) {
	ctx := context.Background()
	repos, err := OpenExecution(DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	const projectID = "notebook-run-project"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.NotebookRunSuite(t, repos.Notebook, projectID)
}
