package viewer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/storage"
)

// ErrInvalidArtifactRef marks an Open whose run id, step or artifact name
// is not a single path-safe name.
var ErrInvalidArtifactRef = errors.New("invalid artifact reference")

// ErrRunNotFound marks an Open whose run does not exist in the project.
var ErrRunNotFound = errors.New("run not found")

// Manager orchestrates viewer lifecycle: start, stop, TTL cleanup, and artifact materialization.
type Manager struct {
	repo    Repository
	runs    run.Repository
	drivers map[string]Driver
	store   storage.Store
}

// NewManager builds a Manager. runs answers whether a viewer's run belongs
// to the viewer's project.
func NewManager(repo Repository, runs run.Repository, store storage.Store) *Manager {
	return &Manager{
		repo:    repo,
		runs:    runs,
		drivers: make(map[string]Driver),
		store:   store,
	}
}

func (m *Manager) RegisterDriver(d Driver) {
	m.drivers[d.Type()] = d
}

// Open finds an existing running viewer or starts a new one.
func (m *Manager) Open(ctx context.Context, projectID, runID, stepName, artifact, typ string) (*Viewer, bool, error) {
	existing, err := m.repo.FindRunning(ctx, projectID, runID, stepName, artifact, typ)
	if err == nil && existing != nil {
		return existing, false, nil
	}

	d, ok := m.drivers[typ]
	if !ok {
		return nil, false, fmt.Errorf("unsupported viewer type %q", typ)
	}

	for _, seg := range []string{runID, stepName, artifact} {
		if err := objectkey.CheckSegment(seg); err != nil {
			return nil, false, fmt.Errorf("open viewer: %w: %v", ErrInvalidArtifactRef, err)
		}
	}
	r, err := m.runs.Get(ctx, projectID, runID)
	if err != nil {
		return nil, false, fmt.Errorf("open viewer: get run: %w", err)
	}
	if r == nil {
		return nil, false, fmt.Errorf("open viewer: %w: %s", ErrRunNotFound, runID)
	}

	now := time.Now().UTC()
	exp := now.Add(DefaultTTL)
	v := &Viewer{
		ID:        genID(),
		ProjectID: projectID,
		Type:      typ,
		RunID:     runID,
		StepName:  stepName,
		Artifact:  artifact,
		Status:    StatusStarting,
		CreatedAt: now,
		UpdatedAt: now,
		ExpiresAt: &exp,
	}

	if err := m.repo.Create(ctx, v); err != nil {
		return nil, false, fmt.Errorf("create viewer record: %w", err)
	}

	localPath, tempDir, err := m.materialize(ctx, v)
	if err != nil {
		_ = m.repo.UpdateStatus(ctx, projectID, v.ID, StatusFailed, "", 0, "")
		return nil, false, fmt.Errorf("materialize artifact: %w", err)
	}
	v.WorkDir = tempDir // temp dir to clean up on stop

	if err := d.Start(ctx, v, localPath); err != nil {
		if tempDir != "" {
			_ = os.RemoveAll(tempDir)
		}
		_ = m.repo.UpdateStatus(ctx, projectID, v.ID, StatusFailed, "", 0, "")
		return nil, false, fmt.Errorf("start viewer: %w", err)
	}

	if err := m.repo.UpdateStatus(ctx, projectID, v.ID, StatusRunning, v.Endpoint, v.PID, v.WorkDir); err != nil {
		if d, ok := m.drivers[v.Type]; ok {
			_ = d.Stop(ctx, v)
		}
		if tempDir != "" {
			_ = os.RemoveAll(tempDir)
		}
		return nil, false, err
	}
	v.Status = StatusRunning
	return v, true, nil
}

// Stop kills the viewer process and cleans up resources.
func (m *Manager) Stop(ctx context.Context, projectID, id string) error {
	v, err := m.repo.Get(ctx, projectID, id)
	if err != nil || v == nil {
		return err // already gone: nothing to stop
	}
	return m.stop(ctx, v)
}

// StopProject stops every viewer of the project and removes its rows. It
// is a step of project delete.
func (m *Manager) StopProject(ctx context.Context, projectID string) error {
	viewers, err := m.repo.List(ctx, projectID)
	if err != nil {
		return fmt.Errorf("list viewers: %w", err)
	}
	for _, v := range viewers {
		if err := m.stop(ctx, v); err != nil {
			return fmt.Errorf("stop viewer %s: %w", v.ID, err)
		}
	}
	return nil
}

func (m *Manager) stop(ctx context.Context, v *Viewer) error {
	if d, ok := m.drivers[v.Type]; ok {
		if err := d.Stop(ctx, v); err != nil {
			slog.Warn("viewer stop error", "id", v.ID, "err", err)
		}
	}
	if v.WorkDir != "" {
		_ = os.RemoveAll(v.WorkDir)
	}
	return m.repo.Delete(ctx, v.ProjectID, v.ID)
}

// CleanupExpired stops all viewers past their TTL.
func (m *Manager) CleanupExpired(ctx context.Context) {
	expired, err := m.repo.ListExpired(ctx)
	if err != nil {
		slog.Warn("viewer cleanup: list expired", "err", err)
		return
	}
	for _, v := range expired {
		if err := m.stop(ctx, v); err != nil {
			slog.Warn("viewer cleanup: stop", "id", v.ID, "err", err)
		}
	}
}

// MarkStaleFailed is called on server startup to reset viewers whose processes died.
func (m *Manager) MarkStaleFailed(ctx context.Context) {
	if err := m.repo.MarkStaleFailed(ctx); err != nil {
		slog.Warn("viewer: mark stale failed", "err", err)
	}
}

// materialize downloads the artifact's objects from the store into a temp
// dir, returned both as the path to serve and as the dir to remove on stop.
func (m *Manager) materialize(ctx context.Context, v *Viewer) (localPath, tempDir string, err error) {
	prefix := objectkey.Artifact(v.ProjectID, v.RunID, v.StepName, v.Artifact) + "/"
	objs, err := m.store.List(ctx, prefix, "")
	if err != nil {
		return "", "", fmt.Errorf("list objects: %w", err)
	}

	tmp, err := os.MkdirTemp("", "piper-viewer-"+v.ID+"-")
	if err != nil {
		return "", "", err
	}
	destination, err := os.OpenRoot(tmp)
	if err != nil {
		_ = os.RemoveAll(tmp)
		return "", "", err
	}
	defer func() { _ = destination.Close() }()

	for _, obj := range objs {
		if !strings.HasPrefix(obj.Key, prefix) {
			_ = os.RemoveAll(tmp)
			return "", "", fmt.Errorf("object key %q is outside requested prefix", obj.Key)
		}
		rel := strings.TrimPrefix(obj.Key, prefix)
		if rel == "" {
			continue
		}
		name, err := cleanMaterializedPath(rel)
		if err != nil {
			_ = os.RemoveAll(tmp)
			return "", "", fmt.Errorf("unsafe object key %q: %w", obj.Key, err)
		}
		if err := destination.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			_ = os.RemoveAll(tmp)
			return "", "", err
		}
		rc, err := m.store.Get(ctx, obj.Key)
		if err != nil {
			_ = os.RemoveAll(tmp)
			return "", "", err
		}
		f, err := destination.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
		if err != nil {
			_ = rc.Close()
			_ = os.RemoveAll(tmp)
			return "", "", err
		}
		_, copyErr := io.Copy(f, rc)
		_ = rc.Close()
		_ = f.Close()
		if copyErr != nil {
			_ = os.RemoveAll(tmp)
			return "", "", copyErr
		}
	}

	return tmp, tmp, nil
}

func cleanMaterializedPath(value string) (string, error) {
	raw := strings.ReplaceAll(strings.TrimSpace(value), `\`, "/")
	if strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("path must be relative")
	}
	clean := path.Clean(raw)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("path escapes materialization root")
	}
	return filepath.FromSlash(clean), nil
}

func genID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "viewer-" + hex.EncodeToString(b)
}
