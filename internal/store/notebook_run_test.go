package store_test

import (
	"context"
	"testing"

	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/store/repotest"
)

// recordNotebookRun creates a running notebook and ends its run, which writes
// one notebook_history row.
func recordNotebookRun(t *testing.T, repos *execstore.Repos, projectID, name string) {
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
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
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

func TestHistoryFilter(t *testing.T) {
	ctx := context.Background()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	const projectID = "history-filter-project"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.HistoryFilterSuite(t, repos.Notebook, repos.Serving, projectID)
}
