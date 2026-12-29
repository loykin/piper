package execplane

import (
	"context"
	"fmt"

	"github.com/loykin/piper/internal/projectcleanup"
)

// projectCleanupDeps assembles the projectcleanup.Deps used by project
// delete (DeleteProject) from the managers and repositories this *App owns.
func (p *App) projectCleanupDeps() projectcleanup.Deps {
	return projectcleanup.Deps{
		Notebooks:       p.notebookManager,
		NotebookRepo:    p.repos.Notebook,
		Volumes:         p.repos.NotebookVolume,
		Services:        p.serving.manager,
		ServiceRepo:     p.repos.Serving,
		TensorBoards:    p.tensorboards,
		TensorBoardRepo: p.repos.TensorBoard,
		Runs:            p.runs,
		RunRepo:         p.repos.Run,
		Store:           p.store,
		OutputDir:       p.cfg.OutputDir,
	}
}

// CleanupProjectLiveResources stops every live run, notebook, service and
// TensorBoard of projectID and deletes its notebooks, released volumes, services
// and TensorBoards. Exported so it can be invoked directly (e.g. by tests or an
// operator tool); project delete runs it as its first step (DeleteProject).
func (p *App) CleanupProjectLiveResources(ctx context.Context, projectID string) error {
	return p.projectCleanupDeps().CleanupLiveResources(ctx, projectID)
}

// CreateProject creates this installation's own projects row for projectID,
// the parent of every project-owned row and the input of the project token.
// It is idempotent: an existing row keeps its created_at. The local and the
// remote Member client both call it (memberclient.Client.CreateProject)
// before the Home writes the directory entry.
func (p *App) CreateProject(ctx context.Context, projectID string) error {
	if err := p.repos.Project.Create(ctx, projectID); err != nil {
		return fmt.Errorf("create project row: %w", err)
	}
	return nil
}

// DeleteProject is the project delete of the installation that owns the
// project (docs/playbooks/backend/deletion.md): stop the live workloads,
// purge the statistics, remove the storage prefix and the local work and
// cache directories, then delete this installation's projects row, whose
// ON DELETE CASCADE removes the project-owned rows. Each step aborts the
// delete on failure, so the row survives for a retry. The local and the
// remote Member client both call it (memberclient.Client.DeleteProject).
func (p *App) DeleteProject(ctx context.Context, projectID string) error {
	deps := p.projectCleanupDeps()
	if err := deps.CleanupLiveResources(ctx, projectID); err != nil {
		return fmt.Errorf("clean up live resources: %w", err)
	}
	if err := p.stats.PurgeProject(ctx, projectID); err != nil {
		return err
	}
	if err := deps.RemoveStorage(ctx, projectID); err != nil {
		return fmt.Errorf("remove project storage: %w", err)
	}
	if err := p.repos.Project.Delete(ctx, projectID); err != nil {
		return fmt.Errorf("delete project row: %w", err)
	}
	return nil
}
