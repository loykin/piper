// Package projectfiles deletes the files of a project. They are in the
// artifact store and in folders of this host: copies of stored files for
// services (objectkey.CacheRoot), the workspaces of steps (WorkRoot) and what
// their prepare commands made (PreparedRoot). Only this package knows which of
// them a run, a stored file or a project has, so nothing is forgotten when
// one goes. It does not know why something is deleted, nor whether it is in use.
package projectfiles

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/prepared"
	"github.com/loykin/piper/internal/storage"
)

type Files struct {
	store     storage.Store
	outputDir string
}

func New(store storage.Store, outputDir string) *Files {
	return &Files{store: store, outputDir: outputDir}
}

// Delete removes the stored file or folder key names, and this host's copy of
// it. found is false when the store has none.
func (f *Files) Delete(ctx context.Context, key string) (found bool, err error) {
	found, err = storage.DeletePath(ctx, f.store, key)
	if err != nil {
		return found, err
	}
	return found, os.RemoveAll(objectkey.LocalPath(objectkey.CacheRoot(f.outputDir), key))
}

// DeleteRun removes everything a run wrote: its artifacts and logs, and the
// workspaces of its steps. One failing does not keep the other; a repeat is fine.
func (f *Files) DeleteRun(ctx context.Context, projectID, runID string) error {
	key := objectkey.Run(projectID, runID)
	_, err := f.Delete(ctx, key)
	return errors.Join(err, os.RemoveAll(objectkey.LocalPath(objectkey.WorkRoot(f.outputDir), key)))
}

// DeleteProject removes every object under the project's prefix, also those no
// row names, and its folders on this host.
func (f *Files) DeleteProject(ctx context.Context, projectID string) error {
	key := objectkey.Project(projectID)
	if err := storage.DeletePrefix(ctx, f.store, key); err != nil {
		return fmt.Errorf("delete project objects: %w", err)
	}
	for _, root := range []string{objectkey.WorkRoot(f.outputDir), objectkey.CacheRoot(f.outputDir), objectkey.PreparedRoot(f.outputDir)} {
		if err := os.RemoveAll(objectkey.LocalPath(root, key)); err != nil {
			return fmt.Errorf("remove local project directory: %w", err)
		}
	}
	return nil
}

// DeletePreparedBefore removes the prepared directories last used before cutoff.
func (f *Files) DeletePreparedBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	return prepared.Purge(ctx, objectkey.PreparedRoot(f.outputDir), cutoff)
}
