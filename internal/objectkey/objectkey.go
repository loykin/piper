// Package objectkey is the only code that builds a storage key or a local
// path derived from one (docs/design/project-isolation.md §1).
//
// Inputs other than an upload's file path are server-generated or
// already-validated identifiers (project, run and version ids are
// server-generated; upload, step and artifact names are validated as path
// components by Pipeline.Validate), so a bad segment is a programming error
// and panics. A caller holding a segment taken from a request validates it
// with CheckSegment first. An upload's file path is user input and is
// cleaned with CleanUploadPath.
//
// Key layout; a run's or template version's id says what it is of
// (internal/nameid), and that is the folder it is in:
//
//	projects/<p>/                                            Project
//	projects/<p>/runs/<pipeline>/<run>/                      Run
//	projects/<p>/runs/<pipeline>/<run>/<step>/               Step
//	projects/<p>/runs/<pipeline>/<run>/<step>/<artifact>     Artifact (+ "/…")
//	projects/<p>/runs/<pipeline>/<run>/<step>.<attempt>.log  StepLog
//	projects/<p>/snapshots/<template>/<version id>/          Snapshot
//	projects/<p>/uploads/<name>/                             Upload
package objectkey

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/loykin/piper/internal/nameid"
)

const projectsPrefix = "projects/"

// Projects is the root every project prefix sits under: "projects/".
func Projects() string {
	return projectsPrefix
}

// Project is the prefix of every key a project owns: "projects/<p>/".
func Project(p string) string {
	return projectsPrefix + segment(p) + "/"
}

// Run is the prefix of every artifact of one run: "projects/<p>/runs/<pipeline>/<run>/".
// It is also the run's step workspace path relative to the work root.
func Run(p, run string) string {
	return Project(p) + "runs/" + instance(run)
}

// Step is the prefix of every artifact of one step:
// "projects/<p>/runs/<pipeline>/<run>/<step>/".
func Step(p, run, step string) string {
	return Run(p, run) + segment(step) + "/"
}

// Artifact is the key of one step output artifact, without a trailing slash:
// "projects/<p>/runs/<pipeline>/<run>/<step>/<artifact>". A directory artifact's files
// are under Artifact(...) + "/"; a single-file artifact is the key itself.
func Artifact(p, run, step, artifact string) string {
	return Step(p, run, step) + segment(artifact)
}

// StepLog is the key of one attempt's log: "projects/<p>/runs/<pipeline>/<run>/
// <step>.<attempt>.log". It is beside the step's folder, which is cleared
// before each attempt.
func StepLog(p, run, step string, attempt int) string {
	return Run(p, run) + segment(step) + "." + strconv.Itoa(attempt) + ".log"
}

// Snapshot is the folder of the source files of one template version:
// "projects/<p>/snapshots/<template>/<version id>/".
func Snapshot(p, versionID string) string {
	return Project(p) + "snapshots/" + instance(versionID)
}

// Uploads is the folder of a project's uploads: "projects/<p>/uploads/".
func Uploads(p string) string {
	return Project(p) + "uploads/"
}

// Upload is the folder of one upload: "projects/<p>/uploads/<name>/".
func Upload(p, name string) string {
	return Uploads(p) + segment(name) + "/"
}

// CleanUploadPath validates and normalizes a file's path inside an upload
// (the filename a browser folder pick sends). Backslashes become slashes,
// a leading "/" and "." segments are dropped; ".." and an empty path are
// rejected.
func CleanUploadPath(rel string) (string, error) {
	rel = strings.TrimSpace(strings.ReplaceAll(rel, "\\", "/"))
	for _, s := range strings.Split(rel, "/") {
		if s == ".." {
			return "", fmt.Errorf("invalid file path %q: \"..\" is not allowed", rel)
		}
	}
	cleaned := strings.TrimPrefix(path.Clean("/"+rel), "/")
	if cleaned == "" || cleaned == "." {
		return "", errors.New("file path is required")
	}
	return cleaned, nil
}

// File is the key of a path inside project p that a request names, such as
// "runs/<pipeline>/<run>/train/model"; a folder may end in "/". It rejects an empty
// path and an empty, "." or ".." segment.
func File(p, rel string) (string, error) {
	key := Project(p) + rel
	if _, ok := ProjectOf(key); !ok || rel == "" {
		return "", fmt.Errorf("invalid file path %q", rel)
	}
	return key, nil
}

// ProjectOf returns the project that owns key, for scoping a request on a
// raw key (the /store routes). It rejects a key that is not under
// "projects/<p>/", that starts with "/", or that has an empty, "." or ".."
// segment anywhere.
func ProjectOf(key string) (p string, ok bool) {
	if !strings.HasPrefix(key, projectsPrefix) {
		return "", false
	}
	segs := strings.Split(key, "/")
	for i, s := range segs {
		// A trailing slash (a prefix such as Project(p)) leaves one empty
		// last segment; every other segment must be a real name.
		if s == "" && i == len(segs)-1 && i >= 2 {
			continue
		}
		if s == "" || s == "." || s == ".." {
			return "", false
		}
	}
	if len(segs) < 2 {
		return "", false
	}
	return segs[1], true
}

// LocalPath maps a key (or key prefix) onto a local root:
// filepath.Join(root, filepath.FromSlash(key)). Local roots are
// OutputDir/work (step workspaces), OutputDir/cache (staged copies of
// remote-store objects) and OutputDir/prepared (what prepare commands made).
func LocalPath(root, key string) string {
	return filepath.Join(root, filepath.FromSlash(key))
}

// CheckSegment reports whether s may be used as one key segment. Callers
// that take a run id, step or artifact name from a request check it here
// before calling a constructor, which would panic.
func CheckSegment(s string) error {
	if s == "" || s == "." || s == ".." || strings.ContainsAny(s, `/\`) {
		return fmt.Errorf("invalid name %q", s)
	}
	return nil
}

// instance is the folder of one run or template version, "<name>/<id>/", in
// the folder of all that share the name, which the id says (nameid).
func instance(id string) string {
	return segment(nameid.Name(segment(id))) + "/" + id + "/"
}

func segment(s string) string {
	if CheckSegment(s) != nil {
		panic(fmt.Sprintf("objectkey: invalid key segment %q", s))
	}
	return s
}

// WorkRoot is the root of step workspaces under an output directory:
// OutputDir/work. A step's workspace is
// LocalPath(WorkRoot(outputDir), Run(p, run)+step).
func WorkRoot(outputDir string) string {
	return filepath.Join(outputDir, "work")
}

// CacheRoot is the root of staged copies of remote-store objects under an
// output directory: OutputDir/cache. An object's copy is
// LocalPath(CacheRoot(outputDir), key).
func CacheRoot(outputDir string) string {
	return filepath.Join(outputDir, "cache")
}

// PreparedRoot is the root of the directories that prepare commands made for
// reuse (internal/prepared): OutputDir/prepared. A project's are under
// LocalPath(PreparedRoot(outputDir), Project(p)).
func PreparedRoot(outputDir string) string {
	return filepath.Join(outputDir, "prepared")
}

// StepWorkspace is a step's workspace directory under root (a WorkRoot):
// root/projects/<p>/runs/<pipeline>/<run>/<step>.
func StepWorkspace(root, p, run, step string) string {
	return LocalPath(root, Run(p, run)+segment(step))
}
