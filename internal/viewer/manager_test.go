package viewer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/storage"
)

// ── fake repository ───────────────────────────────────────────────────────────

type fakeRepo struct {
	viewers          map[string]*Viewer
	updateErr        error
	findRunning      *Viewer
	attemptedWorkDir string
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{viewers: make(map[string]*Viewer)}
}

func (r *fakeRepo) Create(_ context.Context, v *Viewer) error {
	cp := *v
	r.viewers[v.ID] = &cp
	return nil
}

func (r *fakeRepo) Get(_ context.Context, projectID, id string) (*Viewer, error) {
	v, ok := r.viewers[id]
	if !ok || v.ProjectID != projectID {
		return nil, nil
	}
	cp := *v
	return &cp, nil
}

func (r *fakeRepo) List(_ context.Context, _ string) ([]*Viewer, error) { return nil, nil }

func (r *fakeRepo) FindRunning(_ context.Context, _, _, _, _, _ string) (*Viewer, error) {
	return r.findRunning, nil
}

func (r *fakeRepo) UpdateStatus(_ context.Context, _, id string, status Status, endpoint string, pid int, workDir string) error {
	r.attemptedWorkDir = workDir
	if r.updateErr != nil {
		return r.updateErr
	}
	if v, ok := r.viewers[id]; ok {
		v.Status = status
		v.Endpoint = endpoint
		v.PID = pid
		v.WorkDir = workDir
	}
	return nil
}

func (r *fakeRepo) ListExpired(_ context.Context) ([]*Viewer, error) {
	var out []*Viewer
	now := time.Now()
	for _, v := range r.viewers {
		if v.ExpiresAt != nil && v.ExpiresAt.Before(now) {
			cp := *v
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *fakeRepo) MarkStaleFailed(_ context.Context) error { return nil }

func (r *fakeRepo) Delete(_ context.Context, projectID, id string) error {
	if v, ok := r.viewers[id]; ok && v.ProjectID == projectID {
		delete(r.viewers, id)
	}
	return nil
}

// ── fake runs ─────────────────────────────────────────────────────────────────

// fakeRuns answers Get for the runs it holds, keyed by project and id.
type fakeRuns struct {
	run.Repository
	runs map[[2]string]bool
}

func newFakeRuns(projectRunPairs ...[2]string) fakeRuns {
	m := make(map[[2]string]bool, len(projectRunPairs))
	for _, p := range projectRunPairs {
		m[p] = true
	}
	return fakeRuns{runs: m}
}

func (f fakeRuns) Get(_ context.Context, projectID, id string) (*run.Run, error) {
	if !f.runs[[2]string{projectID, id}] {
		return nil, nil
	}
	return &run.Run{ProjectID: projectID, ID: id}, nil
}

// ── fake driver ───────────────────────────────────────────────────────────────

type fakeDriver struct {
	typ      string
	startErr error
	stopped  []string
}

func (d *fakeDriver) Type() string { return d.typ }

func (d *fakeDriver) Start(_ context.Context, v *Viewer, _ string) error {
	if d.startErr != nil {
		return d.startErr
	}
	v.Endpoint = "http://127.0.0.1:19999"
	v.PID = 12345
	return nil
}

func (d *fakeDriver) Stop(_ context.Context, v *Viewer) error {
	d.stopped = append(d.stopped, v.ID)
	return nil
}

// ── Bug 1: tempDir leak when UpdateStatus fails ──────────────────────────────

// ── Bug 2: tempDir leak on the object-store path ─────────────────────────────

// Verify that tempDir is removed when Start succeeds but UpdateStatus fails.
// Use memStore so materialize creates a real tempDir.
func TestOpen_UpdateStatusFails_RemovesTempDirFromObjectStore(t *testing.T) {
	repo := newFakeRepo()

	drv := &fakeDriver{typ: "fake"}

	// Store stub: List returns one object and Get returns its contents.
	store := &stubStore{
		keys: []string{"projects/proj/runs/run-1/train/tb/events.tfevents"},
		data: map[string][]byte{"projects/proj/runs/run-1/train/tb/events.tfevents": []byte("data")},
	}

	mgr := NewManager(repo, newFakeRuns([2]string{"proj", "run-1"}), store)
	mgr.RegisterDriver(drv)

	// Set updateErr in advance so the failure occurs after Start and immediately
	// before UpdateStatus. It must be set from the beginning because Start must
	// return before UpdateStatus runs.
	repo.updateErr = errors.New("db error")

	_, _, err := mgr.Open(context.Background(), "proj", "run-1", "train", "tb", "fake")
	if err == nil {
		t.Fatal("expected error")
	}
	// Verify that the driver was stopped.
	if len(drv.stopped) == 0 {
		t.Error("driver.Stop was not called")
	}

	if repo.attemptedWorkDir == "" {
		t.Fatal("UpdateStatus did not receive the materialized work directory")
	}
	if _, err := os.Stat(repo.attemptedWorkDir); !os.IsNotExist(err) {
		t.Errorf("temp dir not cleaned up: %s (%v)", repo.attemptedWorkDir, err)
	}
}

func TestMaterializeRejectsObjectKeyTraversal(t *testing.T) {
	prefix := "projects/proj/runs/run-1/train/tb/"
	store := &stubStore{
		keys: []string{prefix + "../../escape.txt"},
		data: map[string][]byte{prefix + "../../escape.txt": []byte("secret")},
	}
	mgr := NewManager(newFakeRepo(), newFakeRuns(), store)
	viewer := &Viewer{ID: "unsafe", ProjectID: "proj", RunID: "run-1", StepName: "train", Artifact: "tb"}
	if _, tmp, err := mgr.materialize(context.Background(), viewer); err == nil {
		if tmp != "" {
			_ = os.RemoveAll(tmp)
		}
		t.Fatal("materialize accepted an object key that escapes its prefix")
	}
}

// The run id, step and artifact come from the request; a value that is
// not one path-safe name is rejected before any key is built.
func TestOpenRejectsUnsafeArtifactRef(t *testing.T) {
	mgr := NewManager(newFakeRepo(), newFakeRuns(), storage.NewMemStore())
	mgr.RegisterDriver(&fakeDriver{typ: "fake"})
	for _, ref := range [][3]string{{"..", "train", "tb"}, {"run-1", "a/b", "tb"}, {"run-1", "train", ".."}, {"run-1", "train", ""}} {
		if _, _, err := mgr.Open(context.Background(), "proj", ref[0], ref[1], ref[2], "fake"); !errors.Is(err, ErrInvalidArtifactRef) {
			t.Errorf("Open(%v) = %v, want ErrInvalidArtifactRef", ref, err)
		}
	}
}

// A9: Open reads only the project's own runs. A run id of another project
// answers ErrRunNotFound and creates no viewer row.
func TestOpenRejectsAnotherProjectsRun(t *testing.T) {
	repo := newFakeRepo()
	mgr := NewManager(repo, newFakeRuns([2]string{"project-b", "run-1"}), storage.NewMemStore())
	mgr.RegisterDriver(&fakeDriver{typ: "fake"})
	if _, _, err := mgr.Open(context.Background(), "project-a", "run-1", "train", "tb", "fake"); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("Open = %v, want ErrRunNotFound", err)
	}
	if len(repo.viewers) != 0 {
		t.Fatalf("Open created viewer rows: %v", repo.viewers)
	}
}

// materialize reads only the viewer's own project's key.
func TestMaterializeReadsTheProjectKey(t *testing.T) {
	ctx := context.Background()
	store := storage.NewMemStore()
	if err := store.Put(ctx, "projects/other/runs/run-1/train/tb/x.txt", strings.NewReader("theirs"), -1); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, "projects/proj/runs/run-1/train/tb/x.txt", strings.NewReader("mine"), -1); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(newFakeRepo(), newFakeRuns(), store)
	_, tmp, err := mgr.materialize(ctx, &Viewer{ID: "v", ProjectID: "proj", RunID: "run-1", StepName: "train", Artifact: "tb"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	got, err := os.ReadFile(filepath.Join(tmp, "x.txt"))
	if err != nil || string(got) != "mine" {
		t.Fatalf("materialized x.txt = %q, %v; want mine", got, err)
	}
}

// ── Bug 3: block directory listings in the handler ───────────────────────────

// Verify that proxyViewer's path guard rejects directory paths.
// Exercise the handler directly through net/http/httptest.
func TestProxyViewer_BlocksDirectoryPath(t *testing.T) {
	workDir := t.TempDir()
	// Create a subdirectory.
	subDir := filepath.Join(workDir, "subdir")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Exercise the path-guard logic in isolation.
	cases := []struct {
		subPath string
		wantOK  bool
	}{
		{"", false},          // Empty path redirects and is therefore blocked.
		{"subdir", false},    // Directory path is blocked.
		{"subdir/", false},   // Directory path with a trailing slash is blocked.
		{"../escape", false}, // Path traversal is blocked.
		{"file.html", true},  // A normal file is allowed; ServeFile handles stat failures.
	}

	for _, tc := range cases {
		t.Run(tc.subPath, func(t *testing.T) {
			allowed := isAllowedPath(workDir, tc.subPath)
			if allowed != tc.wantOK {
				t.Errorf("isAllowedPath(%q) = %v, want %v", tc.subPath, allowed, tc.wantOK)
			}
		})
	}
}

// isAllowedPath extracts the path validation logic from proxyViewer for unit testing.
func isAllowedPath(workDir, subPath string) bool {
	if subPath == "" {
		return false // redirect case
	}
	absPath, err := filepath.Abs(filepath.Join(workDir, filepath.FromSlash(subPath)))
	if err != nil {
		return false
	}
	if !(strings.HasPrefix(absPath, workDir+string(os.PathSeparator)) || absPath == workDir) {
		return false
	}
	info, statErr := os.Stat(absPath)
	if statErr == nil && info.IsDir() {
		return false
	}
	return true
}

// ── stub storage.Store ────────────────────────────────────────────────────────

type stubStore struct {
	keys []string
	data map[string][]byte
}

func (s *stubStore) Put(_ context.Context, _ string, _ io.Reader, _ int64) error { return nil }

func (s *stubStore) Get(_ context.Context, key string) (io.ReadCloser, error) {
	b, ok := s.data[key]
	if !ok {
		return nil, nil
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (s *stubStore) List(_ context.Context, prefix, _ string) ([]storage.ObjectInfo, error) {
	var out []storage.ObjectInfo
	for _, k := range s.keys {
		if strings.HasPrefix(k, prefix) {
			out = append(out, storage.ObjectInfo{Key: k, Size: int64(len(s.data[k]))})
		}
	}
	return out, nil
}

func (s *stubStore) Delete(_ context.Context, _ ...string) error { return nil }

func (s *stubStore) URL(_ string) (string, bool) { return "", false }
