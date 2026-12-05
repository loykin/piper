package srcfetch

import (
	"context"
	"fmt"

	"github.com/loykin/piper/pkg/pipeline"
	"github.com/loykin/piper/pkg/storage"
)

// Fetcher fetches source files to the local filesystem before a step executes
type Fetcher interface {
	// Fetch downloads the source into destDir and returns the absolute path of the file to execute
	Fetch(ctx context.Context, run pipeline.Run, destDir string) (filePath string, err error)
}

// New returns the Fetcher for run: git clones run.Repo; a step that reads
// its run's template snapshot (pipeline.Run.UsesSnapshot) downloads
// cfg.Snapshot from cfg.Store. Any other step has nothing to fetch.
func New(run pipeline.Run, cfg Config) (Fetcher, error) {
	switch {
	case run.Source == "git":
		return &GitFetcher{cfg: cfg}, nil
	case run.UsesSnapshot():
		if cfg.Snapshot == "" {
			return nil, fmt.Errorf("source: local with path %q needs its run's template snapshot, and this task has none", run.Path)
		}
		if cfg.Store == nil {
			return nil, fmt.Errorf("source: local: no object store configured to read the template snapshot from")
		}
		return &SnapshotFetcher{Store: cfg.Store, Key: cfg.Snapshot}, nil
	default:
		return nil, fmt.Errorf("step has no source to fetch (source %q, path %q)", run.Source, run.Path)
	}
}

// Config holds what fetchers need: git auth, and the store and key prefix of
// the run's template snapshot (proto.Task.SourceSnapshot, set by the server).
type Config struct {
	GitToken string // HTTP basic auth token (Gitea, GitHub, etc.)
	GitUser  string

	Store    storage.Store
	Snapshot string
}
