package repotest

import (
	"context"
	"errors"
	"testing"

	"github.com/loykin/piper/internal/notebook"
)

// NotebookRuntimeSuite exercises notebook.Repository.SetRuntime: it records
// the fields Driver.Start assigned without touching the status the runtime
// has already reported, and a run the runtime revives keeps them.
func NotebookRuntimeSuite(t *testing.T, repo notebook.Repository, projectID string) {
	t.Helper()
	ctx := context.Background()

	for _, tc := range []struct {
		name, reported, reason string
	}{
		{"nb-rt-running", notebook.StatusRunning, ""},
		{"nb-rt-failed", notebook.StatusFailed, "exited: boom"},
	} {
		if err := repo.Create(ctx, &notebook.NotebookServer{ProjectID: projectID, Name: tc.name, Status: notebook.StatusStarting}); err != nil {
			t.Fatal(err)
		}
		if tc.reported == notebook.StatusFailed {
			if _, err := repo.FinishRun(ctx, projectID, tc.name, tc.reported, tc.reason); err != nil {
				t.Fatal(err)
			}
		} else if err := repo.SetStatus(ctx, projectID, tc.name, tc.reported, tc.reason); err != nil {
			t.Fatal(err)
		}
		if err := repo.SetRuntime(ctx, &notebook.NotebookServer{ProjectID: projectID, Name: tc.name, Status: notebook.StatusStarting,
			Endpoint: "http://started", Token: "tok", WorkDir: "/work", Env: "/work/.venv"}); err != nil {
			t.Fatal(err)
		}
		// Kubernetes restarted the failed container.
		if tc.reported == notebook.StatusFailed {
			if _, err := repo.ApplyStatusReport(ctx, projectID, tc.name, notebook.StatusReport{Status: notebook.StatusRunning}); err != nil {
				t.Fatal(err)
			}
			tc.reported, tc.reason = notebook.StatusRunning, ""
		}
		got, err := repo.Get(ctx, projectID, tc.name)
		if err != nil || got == nil {
			t.Fatalf("get %s: %+v, %v", tc.name, got, err)
		}
		if got.Status != tc.reported || got.Reason != tc.reason || got.Endpoint != "http://started" || got.Token != "tok" ||
			got.WorkDir != "/work" || got.Env != "/work/.venv" {
			t.Fatalf("%s after SetRuntime = %+v", tc.name, got)
		}
	}
	if err := repo.SetRuntime(ctx, &notebook.NotebookServer{ProjectID: projectID, Name: "nb-rt-missing"}); !errors.Is(err, notebook.ErrNotFound) {
		t.Fatalf("SetRuntime on a missing row = %v, want ErrNotFound", err)
	}
}
