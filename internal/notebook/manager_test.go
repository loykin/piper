package notebook

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loykin/piper/internal/history"
)

// errDriverUnavailable is a stand-in error for tests exercising the "driver
// returned an error" path, independent of what specifically caused it.
var errDriverUnavailable = errors.New("notebook: driver unavailable")

// ─── In-memory fakes ──────────────────────────────────────────────────────────

type fakeRepo struct {
	mu      sync.Mutex
	servers map[string]*NotebookServer
	history []*NotebookServer
	// afterGet, when set, runs after Get has read the row (outside the lock):
	// it lands a concurrent write between a caller's read and its next write.
	afterGet func(name string)
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{servers: make(map[string]*NotebookServer)}
}

func (r *fakeRepo) Create(_ context.Context, nb *NotebookServer) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *nb
	r.servers[nb.Name] = &cp
	return nil
}

func (r *fakeRepo) Get(_ context.Context, _, name string) (*NotebookServer, error) {
	r.mu.Lock()
	nb, ok := r.servers[name]
	var cp NotebookServer
	if ok {
		cp = *nb
	}
	hook := r.afterGet
	r.mu.Unlock()
	if hook != nil {
		hook(name)
	}
	if !ok {
		return nil, nil
	}
	return &cp, nil
}

// SetRuntime mirrors the real store: runtime fields only, never status, and
// endpoint/token stay cleared once the run ended.
func (r *fakeRepo) SetRuntime(_ context.Context, rt *NotebookServer) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	nb, ok := r.servers[rt.Name]
	if !ok {
		return ErrNotFound
	}
	nb.RuntimeID, nb.WorkDir = rt.RuntimeID, rt.WorkDir
	if nb.Status != StatusStopped && nb.Status != StatusFailed {
		nb.Endpoint, nb.Token = rt.Endpoint, rt.Token
	}
	return nil
}

// ApplyStatusReport mirrors the real store: only the columns the report
// carries, rejected when another runtime owns the row.
func (r *fakeRepo) ApplyStatusReport(_ context.Context, _, name, runtimeID string, rep StatusReport) (string, string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	nb, ok := r.servers[name]
	if !ok {
		return "", "", ErrNotFound
	}
	if runtimeID != "" && nb.RuntimeID != "" && nb.RuntimeID != runtimeID {
		return "", "", ErrRuntimeMismatch
	}
	prev := nb.Status
	if rep.Status != "" {
		nb.Status, nb.Reason = rep.Status, rep.Reason
	}
	if rep.Endpoint != "" {
		nb.Endpoint = rep.Endpoint
	}
	if rep.WorkDir != "" {
		nb.WorkDir = rep.WorkDir
	}
	if rep.Token != "" {
		nb.Token = rep.Token
	}
	if rep.PID != 0 {
		nb.PID = rep.PID
	}
	if rep.Env != "" {
		nb.Env = rep.Env
	}
	return prev, nb.VolumeID, nil
}

func (r *fakeRepo) SetStatus(_ context.Context, _, name, status, reason string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	nb, ok := r.servers[name]
	if !ok {
		return errors.New("not found")
	}
	nb.Status = status
	nb.Reason = reason
	return nil
}

// MarkStopping mirrors the real store: it writes only while the notebook
// is live, so a stopped or failed notebook keeps its status and reason.
func (r *fakeRepo) MarkStopping(_ context.Context, _, name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	nb, ok := r.servers[name]
	if !ok {
		return nil
	}
	switch nb.Status {
	case StatusProvisioning, StatusStarting, StatusRunning:
		nb.Status, nb.Reason = StatusStopping, ""
	}
	return nil
}

func (r *fakeRepo) GetByVolumeID(_ context.Context, _, volumeID string) (*NotebookServer, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, nb := range r.servers {
		if nb.VolumeID == volumeID {
			cp := *nb
			return &cp, nil
		}
	}
	return nil, nil
}

func (r *fakeRepo) List(_ context.Context, _ string, _, _ int) ([]*NotebookServer, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*NotebookServer, 0, len(r.servers))
	for _, nb := range r.servers {
		cp := *nb
		out = append(out, &cp)
	}
	return out, nil
}

func (r *fakeRepo) Delete(_ context.Context, _, name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.servers, name)
	return nil
}

func (r *fakeRepo) StartRun(_ context.Context, _, name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	nb, ok := r.servers[name]
	if !ok {
		return errors.New("not found")
	}
	nb.Status = StatusStarting
	nb.Reason = ""
	nb.StartedAt = time.Now()
	return nil
}

// FinishRun mirrors the real store (internal/store/{sqlite,postgres}/
// notebook.go): it ends the run only if the notebook was not already stopped
// or failed, and keeps one history row per run (same StartedAt).
func (r *fakeRepo) FinishRun(_ context.Context, _, name, status, reason string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	nb, ok := r.servers[name]
	if !ok || nb.Status == StatusStopped || nb.Status == StatusFailed {
		return false, nil
	}
	nb.Status = status
	nb.Reason = reason
	nb.Endpoint, nb.PID, nb.Token = "", 0, ""
	cp := *nb
	for i, h := range r.history {
		if h.Name == name && h.StartedAt.Equal(nb.StartedAt) {
			r.history[i] = &cp
			return true, nil
		}
	}
	r.history = append(r.history, &cp)
	return true, nil
}

func (r *fakeRepo) ListHistory(_ context.Context, _ string, _ history.Filter) ([]*NotebookHistory, error) {
	return nil, nil
}

func (r *fakeRepo) CountHistory(_ context.Context, _ string, _ history.Filter) (int, error) {
	return 0, nil
}

func (r *fakeRepo) PurgeHistoryBefore(_ context.Context, _ time.Time) (int64, error) {
	return 0, nil
}

// helper: read history without lock (call only from same test goroutine after sync point)
func (r *fakeRepo) historySnapshot() []*NotebookServer {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*NotebookServer, len(r.history))
	copy(out, r.history)
	return out
}

// helper: read without lock (call only from same test goroutine after sync point)
func (r *fakeRepo) get(name string) *NotebookServer {
	r.mu.Lock()
	defer r.mu.Unlock()
	nb, ok := r.servers[name]
	if !ok {
		return nil
	}
	cp := *nb
	return &cp
}

// ─── fake VolumeRepository ────────────────────────────────────────────────────

type fakeVols struct {
	mu   sync.Mutex
	vols map[string]*NotebookVolume
}

func newFakeVols() *fakeVols {
	return &fakeVols{vols: make(map[string]*NotebookVolume)}
}

func (v *fakeVols) Create(_ context.Context, vol *NotebookVolume) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	cp := *vol
	v.vols[vol.ID] = &cp
	return nil
}

func (v *fakeVols) Get(_ context.Context, projectID, id string) (*NotebookVolume, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	vol, ok := v.vols[id]
	if !ok || vol.ProjectID != projectID {
		return nil, nil
	}
	cp := *vol
	return &cp, nil
}

func (v *fakeVols) List(_ context.Context, _ string, _, _ int) ([]*NotebookVolume, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make([]*NotebookVolume, 0, len(v.vols))
	for _, vol := range v.vols {
		cp := *vol
		out = append(out, &cp)
	}
	return out, nil
}

func (v *fakeVols) Count(_ context.Context, _ string) (int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.vols), nil
}

func (v *fakeVols) SetWorkDir(_ context.Context, _, id, workDir string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	vol, ok := v.vols[id]
	if !ok {
		return ErrNotFound
	}
	vol.WorkDir = workDir
	return nil
}

func (v *fakeVols) SetRuntimeID(_ context.Context, _, id, runtimeID string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	vol, ok := v.vols[id]
	if !ok {
		return ErrNotFound
	}
	vol.RuntimeID = runtimeID
	return nil
}

func (v *fakeVols) SetStatus(_ context.Context, _, id, status string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	vol, ok := v.vols[id]
	if !ok {
		return errors.New("not found")
	}
	vol.Status = status
	return nil
}

func (v *fakeVols) Delete(_ context.Context, _, id string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.vols, id)
	return nil
}

func (v *fakeVols) get(id string) *NotebookVolume {
	v.mu.Lock()
	defer v.mu.Unlock()
	vol, ok := v.vols[id]
	if !ok {
		return nil
	}
	cp := *vol
	return &cp
}

func requireNotebook(t *testing.T, repo *fakeRepo, name string) *NotebookServer {
	t.Helper()
	nb := repo.get(name)
	if nb == nil {
		t.Fatalf("notebook %q should exist", name)
	}
	return nb
}

func requireVolume(t *testing.T, vols *fakeVols, id string) *NotebookVolume {
	t.Helper()
	vol := vols.get(id)
	if vol == nil {
		t.Fatalf("volume %q should exist", id)
	}
	return vol
}

// ─── fake Driver ──────────────────────────────────────────────────────────────

type fakeDriver struct {
	validateErr   error
	newVolumeErr  error
	provisionErr  error
	provisionWork func(*NotebookVolume) // optional side-effect (e.g. set WorkDir)
	startErr      error
	startResult   *NotebookServer // returned by Start (nil → empty &NotebookServer{})
	onStart       func()          // optional side-effect inside Start (e.g. a status report)
	stopErr       error
	deprovErr     error

	provisionDone chan struct{} // closed when ProvisionVolume returns
	startDone     chan struct{} // closed when Start returns
	stopCalled    chan struct{} // closed when Stop is called
	deprovCalled  chan struct{} // closed when DeprovisionVolume is called
}

func newFakeDriver() *fakeDriver {
	return &fakeDriver{
		provisionDone: make(chan struct{}, 1),
		startDone:     make(chan struct{}, 1),
		stopCalled:    make(chan struct{}, 1),
		deprovCalled:  make(chan struct{}, 1),
	}
}

func (d *fakeDriver) ProvisionVolume(_ context.Context, vol *NotebookVolume, _ Notebook) error {
	if d.provisionWork != nil {
		d.provisionWork(vol)
	}
	select {
	case d.provisionDone <- struct{}{}:
	default:
	}
	return d.provisionErr
}

func (d *fakeDriver) Start(_ context.Context, _ Notebook, _ *NotebookVolume, _ string) (*NotebookServer, error) {
	if d.onStart != nil {
		d.onStart()
	}
	select {
	case d.startDone <- struct{}{}:
	default:
	}
	if d.startErr != nil {
		return nil, d.startErr
	}
	if d.startResult != nil {
		return d.startResult, nil
	}
	return &NotebookServer{}, nil
}

func (d *fakeDriver) Stop(_ context.Context, _ *NotebookServer) error {
	select {
	case d.stopCalled <- struct{}{}:
	default:
	}
	return d.stopErr
}

func (d *fakeDriver) DeprovisionVolume(_ context.Context, _ *NotebookVolume) error {
	select {
	case d.deprovCalled <- struct{}{}:
	default:
	}
	return d.deprovErr
}

// waitStart blocks until Start has been called or the timeout expires.
func (d *fakeDriver) waitStart(t *testing.T) {
	t.Helper()
	select {
	case <-d.startDone:
	case <-time.After(2 * time.Second):
		t.Fatal("fakeDriver.Start was not called within 2s")
	}
}

// waitProvision blocks until ProvisionVolume has been called or the timeout expires.
func (d *fakeDriver) waitProvision(t *testing.T) {
	t.Helper()
	select {
	case <-d.provisionDone:
	case <-time.After(2 * time.Second):
		t.Fatal("fakeDriver.ProvisionVolume was not called within 2s")
	}
}

// ─── Create tests ─────────────────────────────────────────────────────────────

// A spec the runtime rejects (k8s: namespace outside runtime.namespaces) is
// refused before any record or volume exists, so the API returns 400 rather
// than leaving a failed notebook behind.
func TestManagerCreateRejectsDriverInvalidSpecBeforePersistence(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	drv.validateErr = errors.New(`namespace "notebooks" is not allowed`)
	m := New(repo, vols, drv)
	spec := Notebook{}
	spec.Metadata.Name = "nb-bad-ns"

	if _, err := m.Create(context.Background(), "project-a", spec, ""); err == nil {
		t.Fatal("Create accepted a spec the driver rejects")
	}
	if repo.get("nb-bad-ns") != nil {
		t.Fatal("Create persisted a notebook record for a rejected spec")
	}
	if len(vols.vols) != 0 {
		t.Fatalf("Create persisted %d volume(s) for a rejected spec", len(vols.vols))
	}
}

// The new-volume rule (k8s: volume.size) is checked synchronously on Create,
// which provisions a volume, and not on CreateWithVolume, which binds an
// existing one.
func TestManagerChecksNewVolumeOnlyWhenProvisioning(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	drv.newVolumeErr = errors.New("volume.size is required for k8s")
	drv.startResult = &NotebookServer{RuntimeID: "w-2", Token: "tok-vol"}
	m := New(repo, vols, drv)
	ctx := context.Background()

	spec := Notebook{}
	spec.Metadata.Name = "nb-new"
	if _, err := m.Create(ctx, "project-a", spec, ""); err == nil || !strings.Contains(err.Error(), "volume.size") {
		t.Fatalf("Create() error = %v, want the new-volume rule", err)
	}
	if repo.get("nb-new") != nil || len(vols.vols) != 0 {
		t.Fatal("Create persisted records for a spec whose volume cannot be provisioned")
	}

	_ = vols.Create(ctx, &NotebookVolume{ProjectID: "project-a", ID: "vol-existing", Label: "old", WorkDir: "/data/old", Status: VolumeStatusReleased})
	spec.Metadata.Name = "nb-attach"
	if _, err := m.CreateWithVolume(ctx, "project-a", spec, "vol-existing", ""); err != nil {
		t.Fatalf("CreateWithVolume() error = %v, want the new-volume rule not applied", err)
	}
}

func TestManager_Create_HappyPath(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	drv.provisionWork = func(vol *NotebookVolume) { vol.WorkDir = "/work/vol1"; vol.RuntimeID = "w-1" }
	drv.startResult = &NotebookServer{RuntimeID: "w-1", Token: "tok-abc", WorkDir: "/work/vol1"}

	m := New(repo, vols, drv)
	spec := Notebook{}
	spec.Metadata.Name = "nb-create"

	nb, err := m.Create(context.Background(), "project-a", spec, "")
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	if nb.Status != StatusProvisioning {
		t.Errorf("Create() initial status = %q, want %q", nb.Status, StatusProvisioning)
	}
	if nb.VolumeID == "" {
		t.Error("Create() VolumeID is empty")
	}

	// Wait for background goroutine to complete both phases.
	drv.waitProvision(t)
	drv.waitStart(t)

	// Allow goroutine to finish writing back.
	time.Sleep(50 * time.Millisecond)

	stored := repo.get("nb-create")
	if stored == nil {
		t.Fatal("server record not found after Create()")
	}
	if stored.RuntimeID != "w-1" {
		t.Errorf("RuntimeID = %q, want %q", stored.RuntimeID, "w-1")
	}
	if stored.Token != "tok-abc" {
		t.Errorf("Token = %q, want %q", stored.Token, "tok-abc")
	}

	vol := vols.get(nb.VolumeID)
	if vol == nil {
		t.Fatal("volume record not found after Create()")
	}
	if vol.WorkDir != "/work/vol1" {
		t.Errorf("vol.WorkDir = %q, want %q", vol.WorkDir, "/work/vol1")
	}
}

func TestManager_Create_DuplicateName(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	m := New(repo, vols, drv)

	spec := Notebook{}
	spec.Metadata.Name = "dup"

	if _, err := m.Create(context.Background(), "project-a", spec, ""); err != nil {
		t.Fatalf("first Create() error: %v", err)
	}
	if _, err := m.Create(context.Background(), "project-a", spec, ""); err == nil {
		t.Fatal("second Create() expected error, got nil")
	}
}

func TestManager_Create_EmptyName(t *testing.T) {
	m := New(newFakeRepo(), newFakeVols(), newFakeDriver())
	_, err := m.Create(context.Background(), "project-a", Notebook{}, "")
	if err == nil {
		t.Fatal("Create() with empty name expected error")
	}
}

func TestManager_Create_InvalidPrepareSpec(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	m := New(repo, vols, drv)

	spec := Notebook{}
	spec.Metadata.Name = "nb-prepare-invalid"
	spec.Spec.Prepare = &NotebookPrepareSpec{
		Steps: []NotebookPrepareStep{
			{Type: "unknown"},
		},
	}

	_, err := m.Create(context.Background(), "project-a", spec, "")
	if err == nil {
		t.Fatal("Create() with invalid prepare spec expected error")
	}
}

func TestManager_Create_ProvisionFails(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	drv.provisionErr = errors.New("disk full")

	m := New(repo, vols, drv)
	spec := Notebook{}
	spec.Metadata.Name = "nb-prov-fail"

	nb, err := m.Create(context.Background(), "project-a", spec, "")
	if err != nil {
		t.Fatalf("Create() itself should not error: %v", err)
	}

	// Wait for background to run ProvisionVolume.
	drv.waitProvision(t)
	time.Sleep(50 * time.Millisecond)

	stored := requireNotebook(t, repo, nb.Name)
	if stored.Status != StatusFailed || stored.Reason != "disk full" {
		t.Errorf("status/reason = %q/%q, want %q/%q", stored.Status, stored.Reason, StatusFailed, "disk full")
	}
	// Volume should be cleaned up.
	if vols.get(nb.VolumeID) != nil {
		t.Error("volume should be deleted after provision failure")
	}
}

func TestManager_Create_StartFails(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	drv.provisionWork = func(vol *NotebookVolume) { vol.WorkDir = "/work/fail-start" }
	drv.startErr = errors.New("no worker available")

	m := New(repo, vols, drv)
	spec := Notebook{}
	spec.Metadata.Name = "nb-start-fail"

	nb, err := m.Create(context.Background(), "project-a", spec, "")
	if err != nil {
		t.Fatalf("Create() itself should not error: %v", err)
	}

	drv.waitProvision(t)
	drv.waitStart(t)
	time.Sleep(50 * time.Millisecond)

	stored := requireNotebook(t, repo, nb.Name)
	if stored.Status != StatusFailed || stored.Reason != "no worker available" {
		t.Errorf("status/reason = %q/%q, want %q/%q", stored.Status, stored.Reason, StatusFailed, "no worker available")
	}
	// Volume should be cleaned up on start failure.
	if vols.get(nb.VolumeID) != nil {
		t.Error("volume should be deleted after start failure")
	}
}

// ─── CreateWithVolume tests ───────────────────────────────────────────────────

func TestManager_CreateWithVolume_HappyPath(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	drv.startResult = &NotebookServer{RuntimeID: "w-2", Token: "tok-vol"}

	m := New(repo, vols, drv)
	ctx := context.Background()

	vol := &NotebookVolume{ProjectID: "project-a", ID: "vol-existing", Label: "old-nb", WorkDir: "/data/old-nb", Status: VolumeStatusReleased}
	_ = vols.Create(ctx, vol)

	spec := Notebook{}
	spec.Metadata.Name = "nb-attach"

	nb, err := m.CreateWithVolume(ctx, "project-a", spec, "vol-existing", "")
	if err != nil {
		t.Fatalf("CreateWithVolume() error: %v", err)
	}
	if nb.Status != StatusStarting {
		t.Errorf("status = %q, want %q", nb.Status, StatusStarting)
	}
	if nb.VolumeID != "vol-existing" {
		t.Errorf("VolumeID = %q, want %q", nb.VolumeID, "vol-existing")
	}

	drv.waitStart(t)
	time.Sleep(50 * time.Millisecond)

	// Volume should be bound.
	v := vols.get("vol-existing")
	if v == nil {
		t.Fatal("volume not found")
	}
	if v.Status != VolumeStatusBound {
		t.Errorf("vol.Status = %q, want %q", v.Status, VolumeStatusBound)
	}
}

func TestManager_CreateWithVolume_VolumeNotFound(t *testing.T) {
	m := New(newFakeRepo(), newFakeVols(), newFakeDriver())
	spec := Notebook{}
	spec.Metadata.Name = "nb-no-vol"
	_, err := m.CreateWithVolume(context.Background(), "project-a", spec, "missing-vol", "")
	if err == nil {
		t.Fatal("expected error for missing volume")
	}
}

func TestManager_CreateWithVolume_VolumeNotReleased(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	m := New(repo, vols, newFakeDriver())
	ctx := context.Background()

	vol := &NotebookVolume{ProjectID: "project-a", ID: "vol-bound", Label: "nb", Status: VolumeStatusBound}
	_ = vols.Create(ctx, vol)

	spec := Notebook{}
	spec.Metadata.Name = "nb-reuse"
	_, err := m.CreateWithVolume(ctx, "project-a", spec, "vol-bound", "")
	if err == nil {
		t.Fatal("expected error for non-released volume")
	}
}

func TestManager_CreateWithVolume_StartFails(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	drv.startErr = errors.New("worker down")

	m := New(repo, vols, drv)
	ctx := context.Background()

	vol := &NotebookVolume{ProjectID: "project-a", ID: "vol-sfail", Label: "sfail", Status: VolumeStatusReleased}
	_ = vols.Create(ctx, vol)

	spec := Notebook{}
	spec.Metadata.Name = "nb-sfail"
	nb, err := m.CreateWithVolume(ctx, "project-a", spec, "vol-sfail", "")
	if err != nil {
		t.Fatalf("CreateWithVolume() should return immediately: %v", err)
	}

	drv.waitStart(t)
	time.Sleep(50 * time.Millisecond)

	stored := repo.get(nb.Name)
	if stored != nil && stored.Status != StatusFailed {
		t.Errorf("status = %q, want %q", stored.Status, StatusFailed)
	}
	// Volume should revert to released.
	v := vols.get("vol-sfail")
	if v == nil {
		t.Fatal("volume should still exist")
	}
	if v.Status != VolumeStatusReleased {
		t.Errorf("vol.Status = %q, want %q", v.Status, VolumeStatusReleased)
	}
}

// ─── Stop tests ───────────────────────────────────────────────────────────────

func TestManager_Stop_RunningServer(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	m := New(repo, vols, drv)
	ctx := context.Background()

	_ = repo.Create(ctx, &NotebookServer{Name: "nb-stop", Status: StatusRunning})

	if err := m.Stop(ctx, "project-a", "nb-stop"); err != nil {
		t.Fatalf("Stop() error: %v", err)
	}

	select {
	case <-drv.stopCalled:
	case <-time.After(time.Second):
		t.Error("driver.Stop not called")
	}

	// The driver accepted the stop: status is "stopping" until the runtime
	// reports the final "stopped" through UpdateStatus.
	nb := repo.get("nb-stop")
	if nb.Status != StatusStopping {
		t.Errorf("status = %q, want %q", nb.Status, StatusStopping)
	}
}

// Stop calls the driver first and writes status only after it succeeds,
// so a driver failure leaves the row as it was.
func TestManager_Stop_DriverFailureLeavesStatusUnchanged(t *testing.T) {
	repo := newFakeRepo()
	drv := newFakeDriver()
	drv.stopErr = errDriverUnavailable
	m := New(repo, newFakeVols(), drv)
	ctx := context.Background()
	_ = repo.Create(ctx, &NotebookServer{Name: "nb-offline", Status: StatusRunning})

	if err := m.Stop(ctx, "project-a", "nb-offline"); !errors.Is(err, errDriverUnavailable) {
		t.Fatalf("Stop() error = %v, want errDriverUnavailable", err)
	}
	nb := repo.get("nb-offline")
	if nb == nil {
		t.Fatal("notebook not found")
	}
	if nb.Status != StatusRunning {
		t.Fatalf("status = %q, want unchanged %q", nb.Status, StatusRunning)
	}
}

// A6: Stop of a failed notebook cleans up the runtime and keeps "failed"
// and its reason, the same rule as serving.
func TestManager_Stop_FailedNotebookKeepsFailedAndReason(t *testing.T) {
	repo := newFakeRepo()
	drv := newFakeDriver()
	m := New(repo, newFakeVols(), drv)
	ctx := context.Background()
	_ = repo.Create(ctx, &NotebookServer{Name: "nb-failed", Status: StatusFailed, Reason: "image pull failed"})

	if err := m.Stop(ctx, "project-a", "nb-failed"); err != nil {
		t.Fatalf("Stop() error: %v", err)
	}
	select {
	case <-drv.stopCalled:
	case <-time.After(time.Second):
		t.Fatal("driver.Stop not called for a failed notebook")
	}
	nb := repo.get("nb-failed")
	if nb.Status != StatusFailed || nb.Reason != "image pull failed" {
		t.Fatalf("after Stop: status=%q reason=%q, want failed with its reason", nb.Status, nb.Reason)
	}
}

func TestManager_Stop_AlreadyStopped(t *testing.T) {
	repo := newFakeRepo()
	m := New(repo, newFakeVols(), newFakeDriver())
	ctx := context.Background()
	_ = repo.Create(ctx, &NotebookServer{Name: "nb-already-stopped", Status: StatusStopped})

	if err := m.Stop(ctx, "project-a", "nb-already-stopped"); err != nil {
		t.Fatalf("Stop() on stopped server should be no-op: %v", err)
	}
}

func TestManager_Stop_NotFound(t *testing.T) {
	m := New(newFakeRepo(), newFakeVols(), newFakeDriver())
	if err := m.Stop(context.Background(), "project-a", "no-such"); err == nil {
		t.Fatal("Stop() on missing server expected error")
	}
}

// ─── Restart tests ────────────────────────────────────────────────────────────

func TestManager_Restart_StoppedServer(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	drv.startResult = &NotebookServer{RuntimeID: "w-rst", Token: "tok-rst"}

	m := New(repo, vols, drv)
	ctx := context.Background()

	vol := &NotebookVolume{ID: "vol-rst", Label: "nb-rst", WorkDir: "/data/rst", Status: VolumeStatusBound}
	_ = vols.Create(ctx, vol)
	_ = repo.Create(ctx, &NotebookServer{Name: "nb-rst", Status: StatusStopped, VolumeID: "vol-rst", WorkDir: "/data/rst"})

	if err := m.Restart(ctx, "project-a", "nb-rst"); err != nil {
		t.Fatalf("Restart() error: %v", err)
	}

	// Status should be "starting" immediately.
	nb := requireNotebook(t, repo, "nb-rst")
	if nb.Status != StatusStarting {
		t.Errorf("status after Restart() = %q, want %q", nb.Status, StatusStarting)
	}

	drv.waitStart(t)
	time.Sleep(50 * time.Millisecond)

	nb = requireNotebook(t, repo, "nb-rst")
	if nb.RuntimeID != "w-rst" {
		t.Errorf("RuntimeID = %q, want %q", nb.RuntimeID, "w-rst")
	}
}

// A restart begins a new run: it records nothing (the previous run was
// recorded when it ended) and stamps the new run's start time.
func TestManager_Restart_StartsNewRunWithoutArchiving(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	drv.startResult = &NotebookServer{RuntimeID: "w-rst"}

	m := New(repo, vols, drv)
	ctx := context.Background()

	vol := &NotebookVolume{ID: "vol-rst", Label: "nb-rst", WorkDir: "/data/rst", Status: VolumeStatusBound}
	_ = vols.Create(ctx, vol)
	before := time.Now().Add(-time.Hour)
	_ = repo.Create(ctx, &NotebookServer{Name: "nb-rst", Status: StatusFailed, VolumeID: "vol-rst", WorkDir: "/data/rst", RuntimeID: "w-old", StartedAt: before})

	if err := m.Restart(ctx, "project-a", "nb-rst"); err != nil {
		t.Fatalf("Restart() error: %v", err)
	}

	if history := repo.historySnapshot(); len(history) != 0 {
		t.Fatalf("history = %+v, want none: a restart records nothing", history)
	}
	nb, _ := repo.Get(ctx, "project-a", "nb-rst")
	if !nb.StartedAt.After(before) {
		t.Fatalf("StartedAt = %v, want the restart time", nb.StartedAt)
	}
}

func TestManager_Restart_AlreadyRunning(t *testing.T) {
	repo := newFakeRepo()
	m := New(repo, newFakeVols(), newFakeDriver())
	ctx := context.Background()
	_ = repo.Create(ctx, &NotebookServer{Name: "nb-running", Status: StatusRunning})

	if err := m.Restart(ctx, "project-a", "nb-running"); err != nil {
		t.Fatalf("Restart() on running server should be no-op: %v", err)
	}
}

func TestManager_Restart_NoVolumeNoWorkDir(t *testing.T) {
	repo := newFakeRepo()
	m := New(repo, newFakeVols(), newFakeDriver())
	ctx := context.Background()
	// Server with empty VolumeID and empty WorkDir — cannot restart.
	_ = repo.Create(ctx, &NotebookServer{Name: "nb-nodir", Status: StatusStopped})

	if err := m.Restart(ctx, "project-a", "nb-nodir"); err == nil {
		t.Fatal("Restart() with no volume and no work_dir expected error")
	}
}

// ─── Delete tests ─────────────────────────────────────────────────────────────

func TestManager_Delete_StoppedServer(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	m := New(repo, vols, drv)
	ctx := context.Background()

	vol := &NotebookVolume{ID: "vol-del", Label: "nb-del", Status: VolumeStatusBound}
	_ = vols.Create(ctx, vol)
	_ = repo.Create(ctx, &NotebookServer{Name: "nb-del", Status: StatusStopped, VolumeID: "vol-del"})

	if err := m.Delete(ctx, "project-a", "nb-del"); err != nil {
		t.Fatalf("Delete() error: %v", err)
	}

	if repo.get("nb-del") != nil {
		t.Error("server record should be deleted")
	}
	v := vols.get("vol-del")
	if v == nil {
		t.Fatal("volume should still exist after delete")
	}
	if v.Status != VolumeStatusReleased {
		t.Errorf("vol.Status = %q, want %q", v.Status, VolumeStatusReleased)
	}
}

func TestManager_Delete_RunningServerCallsStop(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	m := New(repo, vols, drv)
	ctx := context.Background()

	vol := &NotebookVolume{ID: "vol-del-run", Label: "nb-del-run", Status: VolumeStatusBound}
	_ = vols.Create(ctx, vol)
	_ = repo.Create(ctx, &NotebookServer{Name: "nb-del-run", Status: StatusRunning, VolumeID: "vol-del-run"})

	if err := m.Delete(ctx, "project-a", "nb-del-run"); err != nil {
		t.Fatalf("Delete() error: %v", err)
	}

	select {
	case <-drv.stopCalled:
	case <-time.After(time.Second):
		t.Error("driver.Stop should be called when deleting a running server")
	}
}

// A failed or still-starting K8s notebook keeps a crash-looping Pod (and a
// pinned PVC) until its StatefulSet is scaled down, so Delete must stop it
// too — a live QA pass found project deletion leaving exactly that behind.
func TestManager_Delete_NonRunningServerCallsStop(t *testing.T) {
	for _, status := range []string{StatusFailed, StatusStarting, StatusProvisioning} {
		t.Run(status, func(t *testing.T) {
			repo := newFakeRepo()
			drv := newFakeDriver()
			m := New(repo, newFakeVols(), drv)
			ctx := context.Background()
			_ = repo.Create(ctx, &NotebookServer{Name: "nb", Status: status})

			if err := m.Delete(ctx, "project-a", "nb"); err != nil {
				t.Fatalf("Delete() error: %v", err)
			}
			select {
			case <-drv.stopCalled:
			case <-time.After(time.Second):
				t.Fatalf("driver.Stop not called for a %s notebook", status)
			}
			// A failed notebook's run was recorded when it failed; deleting
			// it records nothing more. Any other run ends here, as stopped.
			history := repo.historySnapshot()
			if status == StatusFailed {
				if len(history) != 0 {
					t.Fatalf("history = %+v, want none for an already failed notebook", history)
				}
				return
			}
			if len(history) != 1 || history[0].Status != StatusStopped {
				t.Fatalf("archived status = %+v, want %q", history, StatusStopped)
			}
		})
	}
}

// TestManager_Delete_ArchivesStoppedNotRunning is a regression test for AM:
// deleting a running notebook used to archive the pre-stop "running" status
// as the history row's Final Status forever, since repo.Delete re-reads
// whatever status is currently persisted and Manager.Delete never updated
// it after a successful driver.Stop. A "Final Status" that's never actually
// terminal makes the history view unusable for audit/ops.
func TestManager_Delete_ArchivesStoppedNotRunning(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	m := New(repo, vols, drv)
	ctx := context.Background()

	_ = repo.Create(ctx, &NotebookServer{Name: "nb-del-status", Status: StatusRunning})

	if err := m.Delete(ctx, "project-a", "nb-del-status"); err != nil {
		t.Fatalf("Delete() error: %v", err)
	}

	history := repo.historySnapshot()
	if len(history) != 1 {
		t.Fatalf("history len = %d, want 1", len(history))
	}
	if history[0].Status != StatusStopped {
		t.Fatalf("archived Final Status = %q, want %q", history[0].Status, StatusStopped)
	}
}

func TestManager_Delete_DoesNotRemoveRecordWhenStopFails(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	drv.stopErr = errDriverUnavailable
	m := New(repo, vols, drv)
	ctx := context.Background()

	_ = repo.Create(ctx, &NotebookServer{Name: "nb-orphan", Status: StatusRunning})

	if err := m.Delete(ctx, "project-a", "nb-orphan"); err == nil {
		t.Fatal("Delete() expected stop error")
	}
	if repo.get("nb-orphan") == nil {
		t.Fatal("server record was deleted even though runtime cleanup failed")
	}
}

func TestManager_Delete_NotFound(t *testing.T) {
	m := New(newFakeRepo(), newFakeVols(), newFakeDriver())
	if err := m.Delete(context.Background(), "project-a", "ghost"); err == nil {
		t.Fatal("Delete() on missing server expected error")
	}
}

// ─── PurgeVolume tests ────────────────────────────────────────────────────────

func TestManager_PurgeVolume_ReleasedVolume(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	m := New(repo, vols, drv)
	ctx := context.Background()

	vol := &NotebookVolume{ProjectID: "project-a", ID: "vol-purge", Label: "old", WorkDir: "/data/old", Status: VolumeStatusReleased}
	_ = vols.Create(ctx, vol)

	if err := m.PurgeVolume(ctx, "project-a", "vol-purge"); err != nil {
		t.Fatalf("PurgeVolume() error: %v", err)
	}

	select {
	case <-drv.deprovCalled:
	case <-time.After(time.Second):
		t.Error("driver.DeprovisionVolume should be called")
	}
	if vols.get("vol-purge") != nil {
		t.Error("volume record should be deleted after purge")
	}
}

func TestManager_PurgeVolume_BoundVolume(t *testing.T) {
	vols := newFakeVols()
	m := New(newFakeRepo(), vols, newFakeDriver())
	ctx := context.Background()

	vol := &NotebookVolume{ID: "vol-bound-purge", Status: VolumeStatusBound}
	_ = vols.Create(ctx, vol)

	if err := m.PurgeVolume(ctx, "project-a", "vol-bound-purge"); err == nil {
		t.Fatal("PurgeVolume() on bound volume expected error")
	}
}

func TestManager_PurgeVolume_NotFound(t *testing.T) {
	m := New(newFakeRepo(), newFakeVols(), newFakeDriver())
	if err := m.PurgeVolume(context.Background(), "project-a", "no-vol"); err == nil {
		t.Fatal("PurgeVolume() on missing volume expected error")
	}
}

// ─── UpdateStatus tests ───────────────────────────────────────────────────────

func TestManager_UpdateStatus_FullUpdate(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	m := New(repo, vols, newFakeDriver())
	ctx := context.Background()

	vol := &NotebookVolume{ID: "vol-us", Label: "nb-us", WorkDir: "/old", Status: VolumeStatusBound}
	_ = vols.Create(ctx, vol)
	_ = repo.Create(ctx, &NotebookServer{Name: "nb-us", Status: StatusStarting, VolumeID: "vol-us"})

	err := m.UpdateStatus(ctx, "project-a", "", "nb-us", StatusReport{Status: StatusRunning, Endpoint: "http://worker:8888", WorkDir: "/new/workdir", Token: "new-token", PID: 42, Env: "base"})
	if err != nil {
		t.Fatalf("UpdateStatus() error: %v", err)
	}

	nb := requireNotebook(t, repo, "nb-us")
	if nb.Status != StatusRunning {
		t.Errorf("Status = %q, want %q", nb.Status, StatusRunning)
	}
	if nb.Endpoint != "http://worker:8888" {
		t.Errorf("Endpoint = %q", nb.Endpoint)
	}
	if nb.Token != "new-token" {
		t.Errorf("Token = %q", nb.Token)
	}
	if nb.PID != 42 {
		t.Errorf("PID = %d, want 42", nb.PID)
	}
	if nb.Env != "base" {
		t.Errorf("Env = %q", nb.Env)
	}

	// Volume's WorkDir should be updated too.
	v := requireVolume(t, vols, "vol-us")
	if v.WorkDir != "/new/workdir" {
		t.Errorf("vol.WorkDir = %q, want %q", v.WorkDir, "/new/workdir")
	}
}

func TestManager_UpdateStatus_NotFound(t *testing.T) {
	m := New(newFakeRepo(), newFakeVols(), newFakeDriver())
	if err := m.UpdateStatus(context.Background(), "project-a", "", "ghost", StatusReport{Status: StatusRunning}); err == nil {
		t.Fatal("UpdateStatus() on missing server expected error")
	}
}

func TestManagerUpdateStatusRejectsDifferentWorker(t *testing.T) {
	repo := newFakeRepo()
	m := New(repo, newFakeVols(), newFakeDriver())
	ctx := context.Background()
	_ = repo.Create(ctx, &NotebookServer{Name: "nb-owned", RuntimeID: "worker-a", Status: StatusRunning})

	err := m.UpdateStatus(ctx, "project-a", "worker-b", "nb-owned", StatusReport{Status: StatusStopped})
	if err == nil {
		t.Fatal("UpdateStatus() accepted update from non-owner")
	}
	nbOwned := repo.get("nb-owned")
	if nbOwned == nil {
		t.Fatal("notebook not found")
	}
	if nbOwned.Status != StatusRunning {
		t.Fatalf("status = %q, want unchanged %q", nbOwned.Status, StatusRunning)
	}
}

func TestManagerUpdateStatusClearsRuntimeFieldsWhenStopped(t *testing.T) {
	repo := newFakeRepo()
	m := New(repo, newFakeVols(), newFakeDriver())
	ctx := context.Background()
	_ = repo.Create(ctx, &NotebookServer{
		Name:     "nb-stale-runtime",
		Status:   StatusRunning,
		Endpoint: "tunnel://worker-a?target=127.0.0.1:8888",
		PID:      123,
		Token:    "secret",
	})

	if err := m.UpdateStatus(ctx, "project-a", "", "nb-stale-runtime", StatusReport{Status: StatusStopped}); err != nil {
		t.Fatalf("UpdateStatus() error: %v", err)
	}
	nb := repo.get("nb-stale-runtime")
	if nb == nil {
		t.Fatal("notebook not found")
	}
	if nb.Endpoint != "" || nb.PID != 0 || nb.Token != "" {
		t.Fatalf("runtime fields not cleared: endpoint=%q pid=%d token=%q", nb.Endpoint, nb.PID, nb.Token)
	}
}

// The driver-reported failure reason is kept on the record with its status and
// replaced by the next status report, so a restarted notebook does not show
// its old failure.
func TestManager_UpdateStatus_ReasonTravelsWithStatus(t *testing.T) {
	repo := newFakeRepo()
	m := New(repo, newFakeVols(), newFakeDriver())
	ctx := context.Background()
	_ = repo.Create(ctx, &NotebookServer{Name: "nb-reason", Status: StatusStarting})

	if err := m.UpdateStatus(ctx, "project-a", "", "nb-reason", StatusReport{Status: StatusFailed, Reason: "No such image: jupyter/x"}); err != nil {
		t.Fatal(err)
	}
	if nb := requireNotebook(t, repo, "nb-reason"); nb.Reason != "No such image: jupyter/x" {
		t.Fatalf("Reason = %q after failure", nb.Reason)
	}
	if err := m.UpdateStatus(ctx, "project-a", "", "nb-reason", StatusReport{Status: StatusRunning}); err != nil {
		t.Fatal(err)
	}
	if nb := requireNotebook(t, repo, "nb-reason"); nb.Reason != "" {
		t.Fatalf("Reason = %q after running, want empty", nb.Reason)
	}
}

func TestManager_UpdateStatus_PartialUpdate(t *testing.T) {
	repo := newFakeRepo()
	m := New(repo, newFakeVols(), newFakeDriver())
	ctx := context.Background()
	_ = repo.Create(ctx, &NotebookServer{Name: "nb-partial", Status: StatusStarting, Token: "keep-me", PID: 0})

	// Only update status; other fields should be preserved.
	if err := m.UpdateStatus(ctx, "project-a", "", "nb-partial", StatusReport{Status: StatusRunning}); err != nil {
		t.Fatalf("UpdateStatus() error: %v", err)
	}

	nb := requireNotebook(t, repo, "nb-partial")
	if nb.Status != StatusRunning {
		t.Errorf("Status = %q, want %q", nb.Status, StatusRunning)
	}
	if nb.Token != "keep-me" {
		t.Errorf("Token was overwritten: %q", nb.Token)
	}
}

func (r *fakeRepo) Count(ctx context.Context, projectID string) (int, error) {
	items, err := r.List(ctx, projectID, 0, 0)
	return len(items), err
}

func (d *fakeDriver) Remove(context.Context, *NotebookServer) error { return nil }

func (d *fakeDriver) ValidateSpec(Notebook) error { return d.validateErr }

func (d *fakeDriver) ValidateNewVolume(Notebook) error { return d.newVolumeErr }

// ─── Start result vs. reported status ────────────────────────────────────────

// waitRuntimeID polls until the manager recorded Start's result.
func waitRuntimeID(t *testing.T, repo *fakeRepo, name, want string) *NotebookServer {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if nb := repo.get(name); nb != nil && nb.RuntimeID == want {
			return nb
		}
		if time.Now().After(deadline) {
			t.Fatalf("Start's runtime_id %q was not recorded for %q", want, name)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The runtime reports the notebook failed before Start returns (the process
// exits at once). Recording Start's result must keep that status and must not
// bring back the endpoint/token the failure cleared.
func TestManager_Restart_StatusReportedDuringStartIsKept(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	m := New(repo, vols, drv)
	ctx := context.Background()

	_ = vols.Create(ctx, &NotebookVolume{ProjectID: "project-a", ID: "vol-f", WorkDir: "/data/f", Status: VolumeStatusBound})
	_ = repo.Create(ctx, &NotebookServer{Name: "nb-f", Status: StatusStopped, VolumeID: "vol-f", WorkDir: "/data/f"})
	drv.startResult = &NotebookServer{RuntimeID: "w-f", Endpoint: "http://w:8888", Token: "tok-f", WorkDir: "/data/f"}
	drv.onStart = func() {
		if err := m.UpdateStatus(ctx, "project-a", "", "nb-f", StatusReport{Status: StatusFailed, Reason: "exited: boom"}); err != nil {
			t.Errorf("report failed status: %v", err)
		}
	}

	if err := m.Restart(ctx, "project-a", "nb-f"); err != nil {
		t.Fatal(err)
	}
	nb := waitRuntimeID(t, repo, "nb-f", "w-f")
	if nb.Status != StatusFailed || nb.Reason != "exited: boom" {
		t.Fatalf("status/reason = %q/%q, want the reported failed/exited: boom", nb.Status, nb.Reason)
	}
	if nb.Endpoint != "" || nb.Token != "" {
		t.Fatalf("a failed notebook got a live endpoint/token back: %q/%q", nb.Endpoint, nb.Token)
	}
}

// The runtime reports running while the manager records Start's result
// (between any read and write it makes). The report must survive.
func TestManager_Create_StatusReportedWhileRecordingStartIsKept(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	m := New(repo, vols, drv)
	ctx := context.Background()

	drv.startResult = &NotebookServer{RuntimeID: "w-r", Endpoint: "http://w:8888", Token: "tok-r", WorkDir: "/data/r"}
	var once sync.Once
	report := func() {
		once.Do(func() {
			if err := repo.SetStatus(ctx, "project-a", "nb-r", StatusRunning, ""); err != nil {
				t.Errorf("report running: %v", err)
			}
		})
	}
	// Armed by Start: the first read of the row afterwards lets the report land.
	drv.onStart = func() {
		repo.mu.Lock()
		repo.afterGet = func(string) { report() }
		repo.mu.Unlock()
	}

	spec := Notebook{}
	spec.Metadata.Name = "nb-r"
	if _, err := m.Create(ctx, "project-a", spec, ""); err != nil {
		t.Fatal(err)
	}
	waitRuntimeID(t, repo, "nb-r", "w-r")
	report() // no-op if it already landed during recording
	if nb := repo.get("nb-r"); nb.Status != StatusRunning {
		t.Fatalf("status = %q, want the reported %q", nb.Status, StatusRunning)
	}
}

// The volume is released (the notebook deleted) while Start is still
// running. Recording Start's runtime must not bind it again.
func TestManager_CreateWithVolume_VolumeReleasedDuringStartStaysReleased(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	m := New(repo, vols, drv)
	ctx := context.Background()

	_ = vols.Create(ctx, &NotebookVolume{ProjectID: "project-a", ID: "vol-rel", WorkDir: "/data/rel", Status: VolumeStatusReleased})
	drv.startResult = &NotebookServer{RuntimeID: "w-rel"}
	drv.onStart = func() {
		if err := vols.SetStatus(ctx, "project-a", "vol-rel", VolumeStatusReleased); err != nil {
			t.Errorf("release volume: %v", err)
		}
	}

	spec := Notebook{}
	spec.Metadata.Name = "nb-rel"
	if _, err := m.CreateWithVolume(ctx, "project-a", spec, "vol-rel", ""); err != nil {
		t.Fatal(err)
	}
	waitRuntimeID(t, repo, "nb-rel", "w-rel")
	deadline := time.Now().Add(2 * time.Second)
	for requireVolume(t, vols, "vol-rel").RuntimeID != "w-rel" {
		if time.Now().After(deadline) {
			t.Fatal("volume runtime_id was not recorded")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if v := requireVolume(t, vols, "vol-rel"); v.Status != VolumeStatusReleased || v.WorkDir != "/data/rel" {
		t.Fatalf("volume = %+v, want still released with its work dir", v)
	}
}

// Same for Restart: a volume released while Start runs stays released.
func TestManager_Restart_VolumeReleasedDuringStartStaysReleased(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	drv := newFakeDriver()
	m := New(repo, vols, drv)
	ctx := context.Background()

	_ = vols.Create(ctx, &NotebookVolume{ProjectID: "project-a", ID: "vol-rr", WorkDir: "/data/rr", Status: VolumeStatusBound})
	_ = repo.Create(ctx, &NotebookServer{Name: "nb-rr", Status: StatusStopped, VolumeID: "vol-rr", WorkDir: "/data/rr"})
	drv.startResult = &NotebookServer{RuntimeID: "w-rr"}
	drv.onStart = func() {
		if err := vols.SetStatus(ctx, "project-a", "vol-rr", VolumeStatusReleased); err != nil {
			t.Errorf("release volume: %v", err)
		}
	}

	if err := m.Restart(ctx, "project-a", "nb-rr"); err != nil {
		t.Fatal(err)
	}
	waitRuntimeID(t, repo, "nb-rr", "w-rr")
	deadline := time.Now().Add(2 * time.Second)
	for requireVolume(t, vols, "vol-rr").RuntimeID != "w-rr" {
		if time.Now().After(deadline) {
			t.Fatal("volume runtime_id was not recorded")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if v := requireVolume(t, vols, "vol-rr"); v.Status != VolumeStatusReleased {
		t.Fatalf("volume status = %q, want still released", v.Status)
	}
}
