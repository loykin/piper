package repotest

import (
	"context"
	"testing"
	"time"

	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/serving"
)

// ServingRuntimeSuite exercises serving.Repository.SetRuntime: it records the
// fields Driver.Deploy assigned without touching the status the runtime has
// already reported, and keeps endpoint/pid cleared once that status ended.
func ServingRuntimeSuite(t *testing.T, repo serving.Repository, projectID string) {
	t.Helper()
	ctx := context.Background()

	for _, tc := range []struct {
		name, reported string
		reason         string
		wantEndpoint   string
		wantPID        int
	}{
		{"svc-running", serving.StatusRunning, "", "http://deployed", 42},
		{"svc-failed", serving.StatusFailed, "exited; last output: boom", "", 0},
	} {
		if err := repo.Upsert(ctx, &serving.Service{ProjectID: projectID, Name: tc.name, Status: serving.StatusStarting}); err != nil {
			t.Fatal(err)
		}
		if err := repo.SetStatusEndpoint(ctx, projectID, tc.name, tc.reported, tc.reason, ""); err != nil {
			t.Fatal(err)
		}
		if err := repo.SetRuntime(ctx, &serving.Service{ProjectID: projectID, Name: tc.name, Status: serving.StatusStarting,
			Endpoint: "http://deployed", PID: 42, Namespace: "ns"}); err != nil {
			t.Fatal(err)
		}
		got, err := repo.Get(ctx, projectID, tc.name)
		if err != nil || got == nil {
			t.Fatalf("get %s: %+v, %v", tc.name, got, err)
		}
		if got.Status != tc.reported || got.Reason != tc.reason || got.Endpoint != tc.wantEndpoint || got.PID != tc.wantPID ||
			got.Namespace != "ns" {
			t.Fatalf("%s after SetRuntime = %+v", tc.name, got)
		}
	}

	// The row describes the current deployment, so a redeploy starts anew.
	const name = "svc-redeployed"
	deploy := func() *serving.Service {
		if err := repo.Upsert(ctx, &serving.Service{ProjectID: projectID, Name: name, Status: serving.StatusStarting}); err != nil {
			t.Fatal(err)
		}
		got, err := repo.Get(ctx, projectID, name)
		if err != nil || got == nil {
			t.Fatalf("get %s: %+v, %v", name, got, err)
		}
		return got
	}
	first := deploy()
	time.Sleep(5 * time.Millisecond)
	if second := deploy(); !second.CreatedAt.After(first.CreatedAt) {
		t.Fatalf("redeploy kept the first deployment's start %v", second.CreatedAt)
	}

	// A failed service ended when it failed: neither the same report again
	// nor the later delete moves that.
	sink := serving.NewStatusSink(repo)
	failed, err := repo.Get(ctx, projectID, "svc-failed")
	if err != nil || failed == nil {
		t.Fatalf("get svc-failed: %+v, %v", failed, err)
	}
	time.Sleep(5 * time.Millisecond)
	if err := sink.Update(ctx, projectID, failed.Name, failed.Status, failed.Reason, ""); err != nil {
		t.Fatal(err)
	}
	if err := repo.Delete(ctx, projectID, failed.Name); err != nil {
		t.Fatal(err)
	}
	ended, err := repo.ListHistory(ctx, projectID, history.Filter{Name: failed.Name})
	if err != nil || len(ended) != 1 || !ended[0].EndedAt.Equal(failed.UpdatedAt) {
		t.Fatalf("history = %+v, %v, want one row ended at %v", ended, err, failed.UpdatedAt)
	}

	// A stop leaves the endpoint for the runtime's own report to clear.
	if err := repo.SetStatus(ctx, projectID, "svc-running", serving.StatusStopped, ""); err != nil {
		t.Fatal(err)
	}
	if err := sink.Update(ctx, projectID, "svc-running", serving.StatusStopped, "", ""); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.Get(ctx, projectID, "svc-running"); err != nil || got.Endpoint != "" || got.PID != 0 {
		t.Fatalf("stopped service = %+v, %v, want endpoint and pid cleared", got, err)
	}
}
