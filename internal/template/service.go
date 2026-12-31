package template

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/loykin/piper/internal/nameid"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/storage"
)

var (
	// ErrInvalid refuses a submission that cannot be a version; its text says why.
	ErrInvalid = errors.New("invalid pipeline template")
	// ErrVolumeNotFound refuses a volume_id the project does not have.
	ErrVolumeNotFound = errors.New("volume not found")
)

// refusal is one of the errors above, or ErrVersionExists, in the words for the caller.
type refusal struct {
	kind error
	text string
}

func (r refusal) Error() string { return r.text }
func (r refusal) Unwrap() error { return r.kind }

func refuse(kind error, format string, args ...any) error {
	return refusal{kind, fmt.Sprintf(format, args...)}
}

// ServiceDeps are the service's collaborators.
type ServiceDeps struct {
	Templates Repository
	Volumes   notebook.VolumeRepository
	// Workspace reads a notebook volume's live workspace files, for
	// snapshotting local-source pipeline steps into object storage.
	Workspace notebook.WorkspaceReader
	Store     storage.Store
	Parse     func(yaml []byte) (*pipeline.Pipeline, error)
	// ValidatePipeline is the installation runtime's pipeline gate
	// (pipeline.RuntimeValidator): a version it rejects is not stored.
	ValidatePipeline func(*pipeline.Pipeline) error
}

// Service saves template versions, for people over REST and for agents over
// MCP. A version is never changed: every submission is a new one.
type Service struct{ deps ServiceDeps }

// NewService creates a Service.
func NewService(deps ServiceDeps) *Service { return &Service{deps: deps} }

// Submission is a new version and who saves it.
type Submission struct {
	YAML      string
	VolumeID  string
	CreatedBy string
	ClientID  string // the MCP client's name for itself; empty when a person saved it
}

// Submit checks the pipeline and stores it as a new version.
func (s *Service) Submit(ctx context.Context, projectID string, sub Submission) (*Template, error) {
	if strings.TrimSpace(sub.YAML) == "" {
		return nil, refuse(ErrInvalid, "yaml is required")
	}
	pl, err := s.deps.Parse([]byte(sub.YAML))
	if err != nil {
		return nil, refuse(ErrInvalid, "invalid pipeline yaml: %s", err)
	}
	if strings.TrimSpace(pl.Metadata.Name) == "" {
		return nil, refuse(ErrInvalid, "metadata.name is required in pipeline yaml")
	}
	if err := s.deps.ValidatePipeline(pl); err != nil {
		return nil, refuse(ErrInvalid, "invalid pipeline for this runtime: %s", err)
	}

	// The write order is the commit rule: allocate the version, upload the
	// snapshot, then create the row. The row is the commit point; a failure
	// before it leaves at most unreferenced objects under the project's
	// snapshot prefix, which project delete removes.
	// A version the author wrote (metadata.version) is taken as given;
	// otherwise the template gets its next one. The number lives on the row
	// only: the YAML is stored as submitted.
	version := pl.Metadata.Version
	if version == 0 {
		version, err = s.deps.Templates.NextVersion(ctx, projectID, pl.Metadata.Name)
		if err != nil {
			return nil, err
		}
	} else if exists, err := s.deps.Templates.VersionExists(ctx, projectID, pl.Metadata.Name, version); err != nil {
		return nil, err
	} else if exists {
		return nil, refuse(ErrVersionExists, "pipeline template %q version %d already exists; change metadata.version, or remove it to get the next version", pl.Metadata.Name, version)
	}

	id := nameid.Of(pl.Metadata.Name, fmt.Sprintf("%s-v%d", nameid.New(), version))

	// Steps that read source: local run from a snapshot of the volume's
	// files, taken now. A pipeline without them has no snapshot.
	if pipeline.UsesSnapshot(pl) {
		if sub.VolumeID == "" {
			return nil, refuse(ErrInvalid, "volume_id is required when pipeline has local source steps")
		}
		vol, err := s.deps.Volumes.Get(ctx, projectID, sub.VolumeID)
		if err != nil {
			return nil, err
		}
		if vol == nil {
			return nil, ErrVolumeNotFound
		}
		if err := s.uploadSnapshot(ctx, projectID, id, vol, snapshotPaths(pl)); errors.Is(err, fs.ErrNotExist) {
			return nil, refuse(ErrInvalid, "the volume lacks a file the pipeline runs: %s", err)
		} else if err != nil {
			return nil, fmt.Errorf("snapshot upload: %w", err)
		}
	}

	t := &Template{
		ProjectID:   projectID,
		ID:          id,
		Name:        pl.Metadata.Name,
		Version:     version,
		Description: pl.Metadata.Description,
		Tags:        pl.Metadata.Tags,
		YAML:        sub.YAML,
		VolumeID:    sub.VolumeID,
		CreatedBy:   sub.CreatedBy,
		ClientID:    sub.ClientID,
		CreatedAt:   time.Now().UTC(),
	}
	if err := s.deps.Templates.Create(ctx, t); errors.Is(err, ErrVersionExists) {
		return nil, refuse(ErrVersionExists, "concurrent submit conflict, please retry")
	} else if err != nil {
		return nil, err
	}
	return t, nil
}

// snapshotPaths returns the files a template snapshot holds: the entry
// point and deps of every step that reads the snapshot
// (pipeline.Run.UsesSnapshot).
func snapshotPaths(pl *pipeline.Pipeline) []string {
	seen := map[string]bool{}
	var paths []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	for _, step := range pl.Spec.Steps {
		if !step.Run.UsesSnapshot() {
			continue
		}
		add(step.Run.Path)
		for _, dep := range step.Run.Deps {
			add(dep)
		}
	}
	return paths
}

// uploadSnapshot copies local source files/directories into object storage under the snapshot prefix.
// Files are stored at objectkey.Snapshot(p, id)+rel; directories are walked and stored preserving structure.
func (s *Service) uploadSnapshot(ctx context.Context, projectID, versionID string, vol *notebook.NotebookVolume, paths []string) error {
	prefix := objectkey.Snapshot(projectID, versionID)
	for _, written := range paths {
		// "./train.py" is the file train.py; a key has no such parts.
		rel, err := notebook.CleanWorkspacePath(written)
		if err != nil {
			return err
		}

		isDir, size, err := s.deps.Workspace.Stat(ctx, vol, rel)
		if err != nil {
			return fmt.Errorf("stat %s: %w", rel, err)
		}

		if isDir {
			files, err := s.deps.Workspace.ListFiles(ctx, vol, rel)
			if err != nil {
				return fmt.Errorf("list dir %s: %w", rel, err)
			}
			for _, wf := range files {
				subPath := path.Join(rel, wf.Rel)
				if err := s.uploadSnapshotFile(ctx, vol, subPath, prefix+subPath, wf.Size); err != nil {
					return err
				}
			}
			continue
		}
		if err := s.uploadSnapshotFile(ctx, vol, rel, prefix+rel, size); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) uploadSnapshotFile(ctx context.Context, vol *notebook.NotebookVolume, path, key string, size int64) error {
	f, err := s.deps.Workspace.Open(ctx, vol, path)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	if err := s.deps.Store.Put(ctx, key, f, size); err != nil {
		return fmt.Errorf("upload %s: %w", path, err)
	}
	return nil
}
