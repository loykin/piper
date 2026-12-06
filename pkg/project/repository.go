package project

import "context"

// Repository is the control plane's project directory (project_directory):
// name, description and owner of every project the Home routes. It is
// written only by the project handler (create, delete) and the bundled
// default-project seed.
type Repository interface {
	Create(ctx context.Context, project *Project) error
	Get(ctx context.Context, id string) (*Project, error)
	List(ctx context.Context) ([]*Project, error)
	Delete(ctx context.Context, id string) error
}

// ExecutionRepository is an execution plane's own projects table: the parent
// of every project-owned row and the input of the project token. It is
// written only by the owner's CreateProject and DeleteProject and the
// execution-plane seeds (docs/design/control-execution-split.md §2).
type ExecutionRepository interface {
	// Create inserts the row; an existing row is kept with its created_at,
	// so Create is idempotent.
	Create(ctx context.Context, id string) error
	Get(ctx context.Context, id string) (*ExecutionProject, error)
	List(ctx context.Context) ([]*ExecutionProject, error)
	Delete(ctx context.Context, id string) error
}
