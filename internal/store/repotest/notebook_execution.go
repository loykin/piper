package repotest

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/notebook/execution"
)

// NotebookExecutionRepoSuite exercises execution.Repository:
// NotebookExecution CRUD/idempotency/status-scan,
// and the project-level notebook_execution_policy override (design doc
// docs/design/jupyter-mcp-execution.md §5, §7, §9.3, §11.1, §11.2).
func NotebookExecutionRepoSuite(t *testing.T, repo execution.Repository, projectID string) {
	t.Helper()
	ctx := context.Background()

	newExecution := func(notebookName, requestedBy, idemKey string) *execution.NotebookExecution {
		now := time.Now().UTC().Truncate(time.Second)
		id := uuid.NewString()
		return &execution.NotebookExecution{
			ID:              id,
			ProjectID:       projectID,
			NotebookName:    notebookName,
			NotebookPath:    "nb/" + notebookName + ".ipynb",
			ResultPath:      ".piper/executions/" + id + "/result.ipynb",
			Kind:            execution.KindNotebook,
			Status:          execution.StatusQueued,
			RequestedBy:     requestedBy,
			ClientID:        "rest",
			IdempotencyKey:  idemKey,
			RequestHash:     "hash-" + idemKey,
			BaseContentHash: "base-hash",
			QueuedAt:        now,
			UpdatedAt:       now,
		}
	}

	t.Run("Execution_create_get_list_count", func(t *testing.T) {
		notebookName := "exec-" + uuid.NewString()[:8]
		e1 := newExecution(notebookName, "alice", "")
		e2 := newExecution(notebookName, "bob", "")
		if err := repo.CreateExecution(ctx, e1); err != nil {
			t.Fatalf("CreateExecution e1: %v", err)
		}
		if err := repo.CreateExecution(ctx, e2); err != nil {
			t.Fatalf("CreateExecution e2: %v", err)
		}

		got, err := repo.GetExecution(ctx, projectID, e1.ID)
		if err != nil || got == nil || got.RequestedBy != "alice" {
			t.Fatalf("GetExecution = %#v, err=%v, want alice's execution", got, err)
		}

		missing, err := repo.GetExecution(ctx, projectID, "does-not-exist")
		if err != nil || missing != nil {
			t.Fatalf("GetExecution(missing) = %#v, err=%v, want nil, nil", missing, err)
		}

		list, err := repo.ListExecutions(ctx, projectID, notebookName, 0, 0)
		if err != nil {
			t.Fatalf("ListExecutions: %v", err)
		}
		if len(list) != 2 {
			t.Fatalf("ListExecutions returned %d, want 2", len(list))
		}
		count, err := repo.CountExecutions(ctx, projectID, notebookName)
		if err != nil {
			t.Fatalf("CountExecutions: %v", err)
		}
		if count != 2 {
			t.Fatalf("CountExecutions = %d, want 2", count)
		}
		projectList, err := repo.ListExecutions(ctx, projectID, "", 0, 0)
		if err != nil {
			t.Fatalf("ListExecutions(project): %v", err)
		}
		found := map[string]bool{}
		for _, item := range projectList {
			found[item.ID] = true
		}
		if !found[e1.ID] || !found[e2.ID] {
			t.Fatalf("ListExecutions(project) omitted scoped rows: e1=%v e2=%v", found[e1.ID], found[e2.ID])
		}
		projectCount, err := repo.CountExecutions(ctx, projectID, "")
		if err != nil || projectCount < 2 {
			t.Fatalf("CountExecutions(project) = %d, err=%v, want at least 2", projectCount, err)
		}
	})

	t.Run("Execution_update_status_transition_and_not_found", func(t *testing.T) {
		notebookName := "update-" + uuid.NewString()[:8]
		e := newExecution(notebookName, "alice", "")
		if err := repo.CreateExecution(ctx, e); err != nil {
			t.Fatalf("CreateExecution: %v", err)
		}
		now := time.Now().UTC().Truncate(time.Second)
		e.Status = execution.StatusRunning
		e.StartedAt = &now
		e.CurrentCell = 1
		e.TotalCells = 3
		if err := repo.UpdateExecution(ctx, e); err != nil {
			t.Fatalf("UpdateExecution: %v", err)
		}
		got, err := repo.GetExecution(ctx, projectID, e.ID)
		if err != nil {
			t.Fatalf("GetExecution after update: %v", err)
		}
		if got.Status != execution.StatusRunning || got.CurrentCell != 1 || got.TotalCells != 3 {
			t.Fatalf("GetExecution after update = %#v, want running/1/3", got)
		}
		if got.StartedAt == nil || !got.StartedAt.Equal(now) {
			t.Fatalf("StartedAt = %v, want %v", got.StartedAt, now)
		}

		notFound := &execution.NotebookExecution{ID: "nope", ProjectID: projectID}
		if err := repo.UpdateExecution(ctx, notFound); !errors.Is(err, execution.ErrNotFound) {
			t.Fatalf("UpdateExecution(missing): err = %v, want ErrNotFound", err)
		}
	})

	t.Run("Execution_running_and_queued_counts", func(t *testing.T) {
		notebookName := "counts-" + uuid.NewString()[:8]
		running := newExecution(notebookName, "alice", "")
		running.Status = execution.StatusRunning
		queued := newExecution(notebookName, "alice", "")
		queued.Status = execution.StatusQueued
		awaiting := newExecution(notebookName, "alice", "")
		awaiting.Status = execution.StatusAwaitingApproval
		done := newExecution(notebookName, "alice", "")
		done.Status = execution.StatusSucceeded
		for _, e := range []*execution.NotebookExecution{running, queued, awaiting, done} {
			if err := repo.CreateExecution(ctx, e); err != nil {
				t.Fatalf("CreateExecution %s: %v", e.Status, err)
			}
		}

		runningCount, err := repo.CountRunningExecutions(ctx, projectID, notebookName)
		if err != nil {
			t.Fatalf("CountRunningExecutions: %v", err)
		}
		if runningCount != 1 {
			t.Fatalf("CountRunningExecutions = %d, want 1", runningCount)
		}

		queuedCount, err := repo.CountQueuedExecutions(ctx, projectID)
		if err != nil {
			t.Fatalf("CountQueuedExecutions: %v", err)
		}
		if queuedCount < 2 {
			t.Fatalf("CountQueuedExecutions = %d, want at least 2 (queued + awaiting_approval)", queuedCount)
		}
	})

	t.Run("Execution_idempotency_replay_and_conflict", func(t *testing.T) {
		notebookName := "idem-" + uuid.NewString()[:8]
		key := "idem-key-" + uuid.NewString()[:8]
		e := newExecution(notebookName, "alice", key)
		if err := repo.CreateExecution(ctx, e); err != nil {
			t.Fatalf("CreateExecution: %v", err)
		}

		found, err := repo.FindExecutionByIdempotencyKey(ctx, projectID, notebookName, "alice", key)
		if err != nil {
			t.Fatalf("FindExecutionByIdempotencyKey: %v", err)
		}
		if found == nil || found.ID != e.ID {
			t.Fatalf("FindExecutionByIdempotencyKey = %#v, want execution %s", found, e.ID)
		}

		// A different actor with the same key against the same notebook is a
		// distinct logical request — the (project, notebook, actor, key)
		// tuple is the uniqueness/lookup scope (design doc §7.3).
		notFoundForBob, err := repo.FindExecutionByIdempotencyKey(ctx, projectID, notebookName, "bob", key)
		if err != nil {
			t.Fatalf("FindExecutionByIdempotencyKey(bob): %v", err)
		}
		if notFoundForBob != nil {
			t.Fatalf("FindExecutionByIdempotencyKey(bob) = %#v, want nil (different actor)", notFoundForBob)
		}

		// Inserting a second row with the exact same
		// (project, notebook, actor, key) tuple must be rejected by the
		// unique index — the service layer normally prevents this by
		// looking up first, but the DB constraint is the real guarantee
		// under concurrent requests.
		dup := newExecution(notebookName, "alice", key)
		if err := repo.CreateExecution(ctx, dup); !errors.Is(err, execution.ErrConflict) {
			t.Fatalf("CreateExecution duplicate idempotency key: err = %v, want ErrConflict", err)
		}
	})

	t.Run("Execution_list_by_status_for_recovery_scan", func(t *testing.T) {
		notebookName := "recover-" + uuid.NewString()[:8]
		queued := newExecution(notebookName, "alice", "")
		queued.Status = execution.StatusQueued
		running := newExecution(notebookName, "alice", "")
		running.Status = execution.StatusRunning
		cancelling := newExecution(notebookName, "alice", "")
		cancelling.Status = execution.StatusCancelling
		terminal := newExecution(notebookName, "alice", "")
		terminal.Status = execution.StatusFailed
		for _, e := range []*execution.NotebookExecution{queued, running, cancelling, terminal} {
			if err := repo.CreateExecution(ctx, e); err != nil {
				t.Fatalf("CreateExecution %s: %v", e.Status, err)
			}
		}

		active, err := repo.ListExecutionsByStatus(ctx, execution.ActiveExecutionStatuses)
		if err != nil {
			t.Fatalf("ListExecutionsByStatus: %v", err)
		}
		ids := map[string]bool{}
		for _, e := range active {
			ids[e.ID] = true
		}
		for _, want := range []string{queued.ID, running.ID, cancelling.ID} {
			if !ids[want] {
				t.Fatalf("ListExecutionsByStatus missing expected active execution %s; got %d rows", want, len(active))
			}
		}
		if ids[terminal.ID] {
			t.Fatalf("ListExecutionsByStatus incorrectly included a terminal execution")
		}
	})

	// Each field changes alone. A project that set only the other keeps an empty
	// MCPPolicy, for which the caller takes the installation's default.
	t.Run("ExecutionPolicy_changes_one_field_at_a_time", func(t *testing.T) {
		off, on := false, true
		want := execution.ExecutionPolicy{ArtifactContents: true}
		check := func(what string) {
			t.Helper()
			if got, err := repo.GetExecutionPolicy(ctx, projectID); err != nil || got != want {
				t.Fatalf("%s: policy = %+v, %v; want %+v", what, got, err, want)
			}
		}
		check("nothing set")
		for _, step := range []struct {
			change execution.ExecutionPolicyChange
			want   execution.ExecutionPolicy
		}{
			{execution.ExecutionPolicyChange{ArtifactContents: &off}, execution.ExecutionPolicy{}},
			{execution.ExecutionPolicyChange{MCPPolicy: execution.PolicyAllowed}, execution.ExecutionPolicy{MCPPolicy: execution.PolicyAllowed}},
			{execution.ExecutionPolicyChange{ArtifactContents: &on}, execution.ExecutionPolicy{MCPPolicy: execution.PolicyAllowed, ArtifactContents: true}},
			{execution.ExecutionPolicyChange{MCPPolicy: execution.PolicyDisabled}, execution.ExecutionPolicy{MCPPolicy: execution.PolicyDisabled, ArtifactContents: true}},
		} {
			if err := repo.SetExecutionPolicy(ctx, projectID, step.change, "admin-1"); err != nil {
				t.Fatalf("SetExecutionPolicy(%+v): %v", step.change, err)
			}
			want = step.want
			check(fmt.Sprintf("%+v", step.change))
		}
	})
}
