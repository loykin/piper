// Package artifact resolves a ModelService's model reference to the model
// folder it names (docs/design/project-isolation.md §2.1, §7 A5).
//
// Resolve answers "which folder": a run artifact or an upload of the
// caller's project, checked to exist. LocalPath then answers "where on this
// host" for drivers that need a local folder.
package artifact

import (
	"context"
	"fmt"
	"os"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/pkg/pipeline/run"
	"github.com/loykin/piper/pkg/serving"
	"github.com/loykin/piper/pkg/storage"
	"github.com/loykin/piper/pkg/upload"
)

// Model is a resolved model folder.
type Model struct {
	// RunID is the run the artifact came from; empty for an upload.
	RunID string
	// Key is the storage key of the folder.
	Key string
}

// Resolver resolves model references against one installation's
// repositories and store.
type Resolver struct {
	runs      run.Repository
	uploads   upload.Repository
	store     storage.Store
	outputDir string
}

// NewResolver returns a Resolver. store is required.
func NewResolver(runs run.Repository, uploads upload.Repository, store storage.Store, outputDir string) *Resolver {
	return &Resolver{runs: runs, uploads: uploads, store: store, outputDir: outputDir}
}

// notFound carries the user-facing message and matches
// serving.ErrModelNotFound.
type notFound struct{ msg string }

func (e notFound) Error() string        { return e.msg }
func (e notFound) Is(target error) bool { return target == serving.ErrModelNotFound }

// Resolve returns the folder ref names in projectID. Runs and uploads are
// looked up only in projectID, so another project's run id or upload name
// is not found. A from_artifact folder must hold at least one object and a
// from_upload must have its row; otherwise the error matches
// serving.ErrModelNotFound.
func (r *Resolver) Resolve(ctx context.Context, projectID string, ref serving.ModelRef) (Model, error) {
	if ref.FromUpload != "" {
		u, err := r.uploads.GetByName(ctx, projectID, ref.FromUpload)
		if err != nil {
			return Model{}, fmt.Errorf("look up upload %q: %w", ref.FromUpload, err)
		}
		if u == nil {
			return Model{}, notFound{fmt.Sprintf("upload %s not found", ref.FromUpload)}
		}
		return Model{Key: objectkey.Upload(projectID, u.ID)}, nil
	}

	a := ref.FromArtifact
	if a == nil {
		return Model{}, fmt.Errorf("model reference names no source")
	}
	for _, s := range []string{a.Step, a.Artifact} {
		if err := objectkey.CheckSegment(s); err != nil {
			return Model{}, fmt.Errorf("from_artifact: %w", err)
		}
	}
	var rec *run.Run
	var err error
	if a.Run == "" || a.Run == "latest" {
		rec, err = r.runs.GetLatestSuccessful(ctx, projectID, a.Pipeline)
		if err != nil {
			return Model{}, fmt.Errorf("look up latest run of pipeline %q: %w", a.Pipeline, err)
		}
		if rec == nil {
			return Model{}, notFound{fmt.Sprintf("model %s/%s/%s not found: pipeline %s has no successful run", a.Pipeline, a.Step, a.Artifact, a.Pipeline)}
		}
	} else {
		rec, err = r.runs.Get(ctx, projectID, a.Run)
		if err != nil {
			return Model{}, fmt.Errorf("look up run %q: %w", a.Run, err)
		}
		if rec == nil {
			return Model{}, notFound{fmt.Sprintf("model %s/%s/%s of run %s not found", a.Pipeline, a.Step, a.Artifact, a.Run)}
		}
	}
	key := objectkey.Artifact(projectID, rec.ID, a.Step, a.Artifact)
	objs, err := r.store.List(ctx, key+"/", "")
	if err != nil {
		return Model{}, fmt.Errorf("list %s: %w", key, err)
	}
	if len(objs) == 0 {
		return Model{}, notFound{fmt.Sprintf("model %s/%s/%s of run %s not found", a.Pipeline, a.Step, a.Artifact, rec.ID)}
	}
	return Model{RunID: rec.ID, Key: key}, nil
}

// LocalPath returns m's folder on this host. The built-in store already
// holds it on disk; a remote store's folder is staged once under
// OutputDir/cache/<key> and reused (a key never changes content: run
// artifacts are written once per run, uploads once per id).
func (r *Resolver) LocalPath(ctx context.Context, m Model) (string, error) {
	if ls, ok := r.store.(*storage.LocalStore); ok {
		return objectkey.LocalPath(ls.Root(), m.Key), nil
	}
	dest := objectkey.LocalPath(objectkey.CacheRoot(r.outputDir), m.Key)
	if _, err := os.Stat(dest); err == nil {
		return dest, nil
	}
	if err := storage.DownloadDir(ctx, r.store, m.Key, dest); err != nil {
		return "", fmt.Errorf("stage local copy of %s: %w", m.Key, err)
	}
	return dest, nil
}
