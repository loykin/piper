package srcfetch

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/storage"
)

// SnapshotFetcher downloads a template snapshot (every object under Key)
// into destDir, keeping its directory structure, so the entry point finds
// the files submitted next to it. The entry point is destDir/run.path.
type SnapshotFetcher struct {
	Store storage.Store
	Key   string
}

func (f *SnapshotFetcher) Fetch(ctx context.Context, run pipeline.Run, destDir string) (string, error) {
	slog.Info("snapshot source fetch", "key", f.Key, "entry", run.Path, "dest", destDir)
	if err := storage.DownloadDir(ctx, f.Store, f.Key, destDir); err != nil {
		return "", fmt.Errorf("download template snapshot %s: %w", f.Key, err)
	}
	return filepath.Join(destDir, filepath.FromSlash(run.Path)), nil
}
