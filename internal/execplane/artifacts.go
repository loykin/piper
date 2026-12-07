package execplane

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/storage"
)

type artifactFile struct {
	Path       string    `json:"path"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
}

type artifactEntry struct {
	Name  string         `json:"name"`
	Type  string         `json:"type,omitempty"` // viewer hint from pipeline YAML
	Files []artifactFile `json:"files"`
}

type stepArtifacts struct {
	Step      string          `json:"step"`
	Artifacts []artifactEntry `json:"artifacts"`
}

func containsDotDot(p string) bool {
	for _, part := range strings.Split(filepath.ToSlash(p), "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

// listArtifactsStore lists a run's objects (objectkey.Run) grouped by step
// → artifact → files.
func listArtifactsStore(ctx context.Context, st storage.Store, projectID, runID string) ([]stepArtifacts, error) {
	prefix := objectkey.Run(projectID, runID)
	objs, err := st.List(ctx, prefix, "")
	if err != nil {
		return nil, err
	}
	type mk struct{ step, artifact string }
	filesMap := map[mk][]artifactFile{}
	var orderedKeys []mk
	seen := map[mk]bool{}
	for _, obj := range objs {
		rel := strings.TrimPrefix(obj.Key, prefix)
		parts := strings.SplitN(rel, "/", 3)
		if len(parts) < 3 || parts[2] == "" {
			continue
		}
		key := mk{parts[0], parts[1]}
		if !seen[key] {
			seen[key] = true
			orderedKeys = append(orderedKeys, key)
		}
		filesMap[key] = append(filesMap[key], artifactFile{
			Path:       parts[2],
			Size:       obj.Size,
			ModifiedAt: obj.ModifiedAt,
		})
	}
	stepMap := map[string][]artifactEntry{}
	var stepOrder []string
	seenStep := map[string]bool{}
	for _, k := range orderedKeys {
		if !seenStep[k.step] {
			seenStep[k.step] = true
			stepOrder = append(stepOrder, k.step)
		}
		stepMap[k.step] = append(stepMap[k.step], artifactEntry{Name: k.artifact, Files: filesMap[k]})
	}
	var result []stepArtifacts
	for _, step := range stepOrder {
		result = append(result, stepArtifacts{Step: step, Artifacts: stepMap[step]})
	}
	return result, nil
}

// deleteArtifactsFromStore removes a run's objects (objectkey.Run) from the
// artifact repository only — used by artifactTTL retention, which retires a
// run's artifacts without touching the run's record or workspace
// (docs/playbooks/backend/storage.md: the two have independent lifecycles).
func deleteArtifactsFromStore(ctx context.Context, st storage.Store, projectID, runID string) error {
	return storage.DeletePrefix(ctx, st, objectkey.Run(projectID, runID))
}

// deleteRunWorkspace removes a run's step workspaces,
// OutputDir/work/projects/<p>/runs/<run>/ — tied to the run's own lifecycle
// (runTTL / explicit deletion), not to the artifact repository's
// (artifactTTL).
func deleteRunWorkspace(outputDir, projectID, runID string) error {
	if err := os.RemoveAll(objectkey.LocalPath(objectkey.WorkRoot(outputDir), objectkey.Run(projectID, runID))); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// downloadArtifactStore streams one artifact file,
// objectkey.Artifact(p, run, step, …) + rest, from the store. It answers 404
// when the object does not exist. step's first segment is the step name;
// rest is "<artifact>/<path…>" or a single-file artifact's name.
func downloadArtifactStore(w http.ResponseWriter, r *http.Request, st storage.Store, projectID, runID, step, rest string) {
	artifactName, file, _ := strings.Cut(rest, "/")
	key := objectkey.Artifact(projectID, runID, step, artifactName)
	if file != "" {
		key += "/" + file
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, path.Base(rest)))
	if err := storage.ServeHTTP(r.Context(), st, key, w); err != nil {
		w.Header().Del("Content-Disposition")
		http.Error(w, "artifact not found", http.StatusNotFound)
	}
}
