package execplane

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/storage"
)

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
func listArtifactsStore(ctx context.Context, st storage.Store, projectID, runID string) ([]run.StepArtifacts, error) {
	prefix := objectkey.Run(projectID, runID)
	objs, err := st.List(ctx, prefix, "")
	if err != nil {
		return nil, err
	}
	type mk struct{ step, artifact string }
	filesMap := map[mk][]run.ArtifactFile{}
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
		filesMap[key] = append(filesMap[key], run.ArtifactFile{
			Path:       parts[2],
			Size:       obj.Size,
			ModifiedAt: obj.ModifiedAt,
		})
	}
	stepMap := map[string][]run.ArtifactEntry{}
	var stepOrder []string
	seenStep := map[string]bool{}
	for _, k := range orderedKeys {
		if !seenStep[k.step] {
			seenStep[k.step] = true
			stepOrder = append(stepOrder, k.step)
		}
		stepMap[k.step] = append(stepMap[k.step], run.ArtifactEntry{Name: k.artifact, Files: filesMap[k]})
	}
	var result []run.StepArtifacts
	for _, step := range stepOrder {
		result = append(result, run.StepArtifacts{Step: step, Artifacts: stepMap[step]})
	}
	return result, nil
}

// deleteStored deletes the file or folder key names from the store, and the
// copy of it staged for services under OutputDir/cache. found is false when
// the store has none.
func deleteStored(ctx context.Context, st storage.Store, outputDir, key string) (found bool, err error) {
	found, err = storage.DeletePath(ctx, st, key)
	if err != nil {
		return found, err
	}
	return found, os.RemoveAll(objectkey.LocalPath(objectkey.CacheRoot(outputDir), key))
}

// deleteRunWorkspace removes a run's step workspaces,
// OutputDir/work/projects/<p>/runs/<pipeline>/<run>/ — tied to the run's own lifecycle
// (runTTL / explicit deletion), not to the artifact repository's
// (artifactTTL).
func deleteRunWorkspace(outputDir, projectID, runID string) error {
	if err := os.RemoveAll(objectkey.LocalPath(objectkey.WorkRoot(outputDir), objectkey.Run(projectID, runID))); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// artifactFileKey is the key of one artifact file,
// objectkey.Artifact(p, run, step, …) + rest; false for what cannot be one.
// step's first segment is the step name; rest is "<artifact>/<path…>" or a
// single-file artifact's name.
func artifactFileKey(projectID, runID, step, rest string) (string, bool) {
	artifactName, file, _ := strings.Cut(rest, "/")
	for _, seg := range []string{projectID, runID, step, artifactName} {
		if objectkey.CheckSegment(seg) != nil {
			return "", false
		}
	}
	if containsDotDot(rest) {
		return "", false
	}
	key := objectkey.Artifact(projectID, runID, step, artifactName)
	if file != "" {
		key += "/" + file
	}
	return key, true
}

// downloadArtifactStore streams the artifact file at key from the store. It
// answers 404 when the object does not exist.
func downloadArtifactStore(w http.ResponseWriter, r *http.Request, st storage.Store, key string) {
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, path.Base(key)))
	if err := storage.ServeHTTP(r.Context(), st, key, w); err != nil {
		w.Header().Del("Content-Disposition")
		http.Error(w, "artifact not found", http.StatusNotFound)
	}
}
