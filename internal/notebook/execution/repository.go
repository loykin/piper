package execution

import "context"

// Repository is the persistence interface for NotebookExecution records. Implementations live in
// internal/store/sqlite and internal/store/postgres, following the same
// pattern as internal/integration/mlflow.Repository.
type Repository interface {
	// CreateExecution persists a new execution record.
	CreateExecution(ctx context.Context, e *NotebookExecution) error
	// GetExecution returns the execution by (projectID, id), or (nil, nil)
	// if it does not exist.
	GetExecution(ctx context.Context, projectID, id string) (*NotebookExecution, error)
	// FindExecutionByIdempotencyKey looks up a prior execution created by
	// the same actor against the same notebook with the same
	// Idempotency-Key (design doc §7.3's replay scope: "same project,
	// actor, target, key"). Returns (nil, nil) if none exists yet.
	FindExecutionByIdempotencyKey(ctx context.Context, projectID, notebookName, requestedBy, idempotencyKey string) (*NotebookExecution, error)
	// ListExecutions returns executions for (projectID, notebookName),
	// most recently queued first. An empty notebookName lists the project.
	ListExecutions(ctx context.Context, projectID, notebookName string, limit, offset int) ([]*NotebookExecution, error)
	// CountExecutions returns the total number of executions for
	// (projectID, notebookName), ignoring limit/offset. An empty notebookName
	// counts the project.
	CountExecutions(ctx context.Context, projectID, notebookName string) (int, error)
	// UpdateExecution persists changes to an existing execution. Returns
	// ErrNotFound if no row matches (ProjectID, ID).
	UpdateExecution(ctx context.Context, e *NotebookExecution) error
	// CountRunningExecutions returns the number of executions for
	// (projectID, notebookName) currently in StatusRunning — the admission
	// check behind notebook_execution.max_running_per_notebook.
	CountRunningExecutions(ctx context.Context, projectID, notebookName string) (int, error)
	// CountQueuedExecutions returns the number of executions for projectID
	// currently in StatusQueued or StatusAwaitingApproval — the admission
	// check behind notebook_execution.max_queued_per_project.
	CountQueuedExecutions(ctx context.Context, projectID string) (int, error)
	// ListExecutionsByStatus returns every execution (across all projects)
	// currently in one of statuses — used by recovery at Piper startup
	// (design doc §11.2) to find queued/running/cancelling rows left over
	// from before a restart.
	ListExecutionsByStatus(ctx context.Context, statuses []string) ([]*NotebookExecution, error)

	// GetExecutionPolicy returns the project-level notebook_execution.mcp_policy
	// override, or ("", nil) if the project has no override (callers fall
	// back to the system-wide default from config).
	GetExecutionPolicy(ctx context.Context, projectID string) (string, error)
	// SetExecutionPolicy creates or replaces the project-level policy
	// override.
	SetExecutionPolicy(ctx context.Context, projectID, policy, updatedBy string) error
}
