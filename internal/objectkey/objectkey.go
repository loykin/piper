// Package objectkey is the only code that builds a storage key or a local
// path derived from one (docs/design/project-isolation.md §1).
//
// Inputs other than an upload's file path are server-generated or
// already-validated identifiers (project, run, snapshot and upload ids are
// server-generated; step and artifact names are validated as path
// components by Pipeline.Validate), so a bad segment is a programming error
// and panics. A caller holding a segment taken from a request validates it
// with CheckSegment first. An upload's file path is user input and is
// cleaned with CleanUploadPath.
//
// Key layout:
//
//	projects/<p>/                                 Project
//	projects/<p>/runs/<run>/                      Run
//	projects/<p>/runs/<run>/<step>/               Step
//	projects/<p>/runs/<run>/<step>/<artifact>     Artifact (+ "/…")
//	projects/<p>/runs/<run>/<step>.<attempt>.log  StepLog
//	projects/<p>/snapshots/<id>/                  Snapshot
//	projects/<p>/uploads/<id>/                    Upload
package objectkey

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

const projectsPrefix = "projects/"

// The folders of a project. Each has one owner, which alone deletes from it:
// runs the run lifecycle, snapshots the templates, uploads the uploads.
const (
	RunsFolder      = "runs"
	SnapshotsFolder = "snapshots"
	UploadsFolder   = "uploads"
)

// Projects is the root every project prefix sits under: "projects/".
func Projects() string {
	return projectsPrefix
}

// Project is the prefix of every key a project owns: "projects/<p>/".
func Project(p string) string {
	return projectsPrefix + segment(p) + "/"
}

// Run is the prefix of every artifact of one run: "projects/<p>/runs/<run>/".
// It is also the run's step workspace path relative to the work root.
func Run(p, run string) string {
	return Project(p) + RunsFolder + "/" + segment(run) + "/"
}

// Step is the prefix of every artifact of one step:
// "projects/<p>/runs/<run>/<step>/".
func Step(p, run, step string) string {
	return Run(p, run) + segment(step) + "/"
}

// Artifact is the key of one step output artifact, without a trailing slash:
// "projects/<p>/runs/<run>/<step>/<artifact>". A directory artifact's files
// are under Artifact(...) + "/"; a single-file artifact is the key itself.
func Artifact(p, run, step, artifact string) string {
	return Step(p, run, step) + segment(artifact)
}

// StepLog is the key of one attempt's log: "projects/<p>/runs/<run>/
// <step>.<attempt>.log". It is beside the step's folder, which is cleared
// before each attempt.
func StepLog(p, run, step string, attempt int) string {
	return Run(p, run) + segment(step) + "." + strconv.Itoa(attempt) + ".log"
}

// Snapshot is the folder of one template source snapshot:
// "projects/<p>/snapshots/<id>/".
func Snapshot(p, snapshotID string) string {
	return Project(p) + SnapshotsFolder + "/" + segment(snapshotID) + "/"
}

// Upload is the folder of one upload: "projects/<p>/uploads/<id>/". The id
// is server-generated per upload request, so two uploads never share it.
func Upload(p, uploadID string) string {
	return Project(p) + UploadsFolder + "/" + segment(uploadID) + "/"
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
// "runs/<run>/train/model"; a folder may end in "/". It rejects an empty
// path and an empty, "." or ".." segment.
func File(p, rel string) (string, error) {
	key := Project(p) + rel
	if _, ok := ProjectOf(key); !ok || rel == "" {
		return "", fmt.Errorf("invalid file path %q", rel)
	}
	return key, nil
}

// SplitFile splits a path inside a project into its folder (RunsFolder, …),
// the id under it, and the rest: "runs/r1/train/model" is runs, r1 and
// train/model. A missing part is empty.
func SplitFile(rel string) (folder, id, rest string) {
	folder, rest, _ = strings.Cut(rel, "/")
	id, rest, _ = strings.Cut(rest, "/")
	return folder, id, strings.TrimSuffix(rest, "/")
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
// OutputDir/work (step workspaces) and OutputDir/cache (staged copies of
// remote-store objects).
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

// StepWorkspace is a step's workspace directory under root (a WorkRoot):
// root/projects/<p>/runs/<run>/<step>.
func StepWorkspace(root, p, run, step string) string {
	return LocalPath(root, Run(p, run)+segment(step))
}
