// Package artifact finds the stored folder that a manifest names
// (docs/design/project-isolation.md §2.1, §7 A5).
//
// Resolver answers "which folder": an artifact of a run or an upload of the
// caller's project, checked to exist. How the workload gets that folder is
// internal/access.
package artifact

import (
	"context"
	"errors"
	"fmt"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/storage"
	"github.com/loykin/piper/internal/upload"
)

// Ref names an artifact of a pipeline step.
type Ref struct {
	Pipeline string `yaml:"pipeline"` // Pipeline metadata.name
	Step     string `yaml:"step"`     // step name
	Artifact string `yaml:"artifact"` // outputs[].name
	Run      string `yaml:"run"`      // "latest" | <run-id>
}

// ErrNotFound marks a reference that names nothing: a run, an artifact with no
// objects, or an upload that does not exist in the project. The handlers answer
// 400 with its message.
var ErrNotFound = errors.New("not found")

// Folder is a resolved folder of the store.
type Folder struct {
	// RunID is the run the artifact came from; empty for an upload.
	RunID string
	// Key is the storage key of the folder.
	Key string
}

// Resolver resolves references against one installation's
// repositories and store.
type Resolver struct {
	runs  run.Repository
	store storage.Store
}

// NewResolver returns a Resolver. store is required.
func NewResolver(runs run.Repository, store storage.Store) *Resolver {
	return &Resolver{runs: runs, store: store}
}

// notFound carries the user-facing message and matches ErrNotFound.
type notFound struct{ msg string }

func (e notFound) Error() string        { return e.msg }
func (e notFound) Is(target error) bool { return target == ErrNotFound }

// Upload returns the folder of an upload of projectID; another project's is
// ErrNotFound.
func (r *Resolver) Upload(ctx context.Context, projectID, name string) (Folder, error) {
	u, err := upload.Get(ctx, r.store, projectID, name)
	if err != nil {
		return Folder{}, fmt.Errorf("look up upload %q: %w", name, err)
	}
	if u == nil {
		return Folder{}, notFound{fmt.Sprintf("upload %s not found", name)}
	}
	return Folder{Key: objectkey.Upload(projectID, name)}, nil
}

// Artifact returns the folder a names in projectID. The run is looked up only in
// projectID, so another project's run id is ErrNotFound, as is a folder without
// objects; run.ErrDeleted for a run whose files are deleted.
func (r *Resolver) Artifact(ctx context.Context, projectID string, a Ref) (Folder, error) {
	for _, s := range []string{a.Step, a.Artifact} {
		if err := objectkey.CheckSegment(s); err != nil {
			return Folder{}, fmt.Errorf("from_artifact: %w", err)
		}
	}
	var rec *run.Run
	var err error
	if a.Run == "" || a.Run == "latest" {
		rec, err = r.runs.GetLatestSuccessful(ctx, projectID, a.Pipeline)
		if err != nil {
			return Folder{}, fmt.Errorf("look up latest run of pipeline %q: %w", a.Pipeline, err)
		}
		if rec == nil {
			return Folder{}, notFound{fmt.Sprintf("artifact %s/%s/%s not found: pipeline %s has no successful run", a.Pipeline, a.Step, a.Artifact, a.Pipeline)}
		}
	} else {
		rec, err = r.runs.Get(ctx, projectID, a.Run)
		if err != nil {
			return Folder{}, fmt.Errorf("look up run %q: %w", a.Run, err)
		}
		if rec == nil {
			return Folder{}, notFound{fmt.Sprintf("artifact %s/%s/%s of run %s not found", a.Pipeline, a.Step, a.Artifact, a.Run)}
		}
	}
	if rec.Deletion != "" {
		return Folder{}, fmt.Errorf("artifact %s/%s/%s of run %s: %w", a.Pipeline, a.Step, a.Artifact, rec.ID, run.ErrDeleted)
	}
	key := objectkey.Artifact(projectID, rec.ID, a.Step, a.Artifact)
	objs, err := r.store.List(ctx, key+"/", "")
	if err != nil {
		return Folder{}, fmt.Errorf("list %s: %w", key, err)
	}
	if len(objs) == 0 {
		return Folder{}, notFound{fmt.Sprintf("artifact %s/%s/%s of run %s not found", a.Pipeline, a.Step, a.Artifact, rec.ID)}
	}
	return Folder{RunID: rec.ID, Key: key}, nil
}
