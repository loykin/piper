// Package projectcleanup runs the owner's side of project delete
// (docs/playbooks/backend/deletion.md): stop the project's live workloads,
// then remove its storage prefixes. The project row's delete then removes
// every project-owned row through ON DELETE CASCADE.
//
// The owner's App.DeleteProject runs these steps before it deletes its
// projects row; internal/project.Handler's BeforeDelete hook reaches it through
// memberclient.Client.DeleteProject. Like a Kubernetes finalizer, an error
// aborts the delete and the row survives untouched, so the delete can be
// retried.
package projectcleanup

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/runlifecycle"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/storage"
	"github.com/loykin/piper/internal/tensorboard"
)

// Deps holds everything project delete needs to reach the project's
// workloads and storage.
type Deps struct {
	Notebooks       *notebook.Manager
	NotebookRepo    notebook.Repository
	Volumes         notebook.VolumeRepository
	Services        *serving.Manager
	ServiceRepo     serving.Repository
	TensorBoards    *tensorboard.Manager
	TensorBoardRepo tensorboard.Repository
	Runs            *runlifecycle.Manager
	RunRepo         run.Repository
	Store           storage.Store
	// OutputDir is the installation's local data root; the project's work
	// cache and prepared directories live under it (objectkey.WorkRoot,
	// CacheRoot, PreparedRoot).
	OutputDir string
}

// CleanupLiveResources stops every live workload of projectID: it cancels
// non-terminal runs, deletes notebooks and released volumes, services and
// TensorBoards. Rows are not deleted one by one; the project
// row's delete cascades them. Any failure except a run cancel aborts the
// project delete.
func (d Deps) CleanupLiveResources(ctx context.Context, projectID string) error {
	ctx = project.WithContext(ctx, project.Context{ID: projectID})

	if err := d.cancelRuns(ctx, projectID); err != nil {
		return fmt.Errorf("projectcleanup: runs: %w", err)
	}
	if err := d.cleanupNotebooks(ctx, projectID); err != nil {
		return fmt.Errorf("projectcleanup: notebooks: %w", err)
	}
	if err := d.cleanupServices(ctx, projectID); err != nil {
		return fmt.Errorf("projectcleanup: services: %w", err)
	}
	if err := d.cleanupTensorBoards(ctx, projectID); err != nil {
		return fmt.Errorf("projectcleanup: tensorboards: %w", err)
	}
	return nil
}

// RemoveStorage deletes every object under the project's prefix
// (objectkey.Project: run artifacts, template snapshots, uploads, including
// objects no row references) and the project's local work,
// cache and prepared directories. A failure aborts the project delete.
func (d Deps) RemoveStorage(ctx context.Context, projectID string) error {
	if err := storage.DeletePrefix(ctx, d.Store, objectkey.Project(projectID)); err != nil {
		return fmt.Errorf("projectcleanup: delete project objects: %w", err)
	}
	for _, root := range []string{objectkey.WorkRoot(d.OutputDir), objectkey.CacheRoot(d.OutputDir), objectkey.PreparedRoot(d.OutputDir)} {
		if err := os.RemoveAll(objectkey.LocalPath(root, objectkey.Project(projectID))); err != nil {
			return fmt.Errorf("projectcleanup: remove local project directory: %w", err)
		}
	}
	return nil
}

// cancelRuns cancels every non-terminal run owned by projectID. A cancel
// failure is logged and cleanup continues: Queue.Cancel already treats
// remote cancellation as best-effort. A failure listing runs is fatal.
func (d Deps) cancelRuns(ctx context.Context, projectID string) error {
	runs, err := d.RunRepo.List(ctx, projectID, run.RunFilter{})
	if err != nil {
		return fmt.Errorf("list runs: %w", err)
	}
	for _, r := range runs.Items {
		if r.Status == run.StatusRunning {
			if err := d.Runs.CancelRun(ctx, projectID, r.ID); err != nil {
				slog.Warn("projectcleanup: cancel run failed", "project_id", projectID, "run_id", r.ID, "err", err)
			}
		}
	}
	return nil
}

// cleanupNotebooks deletes every notebook owned by projectID (stopping any
// still running) and then purges every volume left in "released" status.
// A notebook Delete failure (e.g. driver.Stop erroring) aborts and
// propagates — this is the deliberate "finalizer blocks on real failure"
// behavior: an operator must know cleanup didn't finish rather than have
// the project silently disappear out from under a still-running notebook.
func (d Deps) cleanupNotebooks(ctx context.Context, projectID string) error {
	notebooks, err := d.NotebookRepo.List(ctx, projectID, notebook.ServerFilter{})
	if err != nil {
		return fmt.Errorf("list notebooks: %w", err)
	}
	for _, nb := range notebooks.Items {
		if err := d.Notebooks.Delete(ctx, projectID, nb.Name); err != nil {
			return fmt.Errorf("delete notebook %q: %w", nb.Name, err)
		}
	}

	volumes, err := d.Volumes.List(ctx, projectID, notebook.VolumeFilter{})
	if err != nil {
		return fmt.Errorf("list notebook volumes: %w", err)
	}
	for _, vol := range volumes.Items {
		if vol.Status != notebook.VolumeStatusReleased {
			slog.Warn("projectcleanup: skipping notebook volume not in released status",
				"project_id", projectID, "volume_id", vol.ID, "status", vol.Status)
			continue
		}
		if err := d.Notebooks.PurgeVolume(ctx, projectID, vol.ID); err != nil {
			return fmt.Errorf("purge notebook volume %q: %w", vol.ID, err)
		}
	}
	return nil
}

// cleanupServices deletes every service owned by projectID (stopping any
// still running). A failure aborts and propagates, same reasoning as
// cleanupNotebooks.
func (d Deps) cleanupServices(ctx context.Context, projectID string) error {
	services, err := d.ServiceRepo.List(ctx, projectID, listing.Query{})
	if err != nil {
		return fmt.Errorf("list services: %w", err)
	}
	for _, svc := range services.Items {
		if err := d.Services.Delete(ctx, projectID, svc.Name); err != nil {
			return fmt.Errorf("delete service %q: %w", svc.Name, err)
		}
	}
	return nil
}

// cleanupTensorBoards does the same for the project's TensorBoards.
func (d Deps) cleanupTensorBoards(ctx context.Context, projectID string) error {
	tbs, err := d.TensorBoardRepo.List(ctx, projectID, listing.Query{})
	if err != nil {
		return fmt.Errorf("list tensorboards: %w", err)
	}
	for _, tb := range tbs.Items {
		if err := d.TensorBoards.Delete(ctx, projectID, tb.Name); err != nil {
			return fmt.Errorf("delete tensorboard %q: %w", tb.Name, err)
		}
	}
	return nil
}
