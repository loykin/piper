package projectcleanup

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/queue"
	"github.com/loykin/piper/internal/runlifecycle"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/storage"
	"github.com/loykin/piper/internal/viewer"
)

// ---- notebook fakes ----

type fakeNotebookRepo struct {
	servers map[string]*notebook.NotebookServer // key: projectID+"/"+name
}

func newFakeNotebookRepo(servers ...*notebook.NotebookServer) *fakeNotebookRepo {
	m := make(map[string]*notebook.NotebookServer, len(servers))
	for _, nb := range servers {
		m[nb.ProjectID+"/"+nb.Name] = nb
	}
	return &fakeNotebookRepo{servers: m}
}
func (r *fakeNotebookRepo) key(projectID, name string) string { return projectID + "/" + name }
func (r *fakeNotebookRepo) Create(_ context.Context, nb *notebook.NotebookServer) error {
	r.servers[r.key(nb.ProjectID, nb.Name)] = nb
	return nil
}
func (r *fakeNotebookRepo) Get(_ context.Context, projectID, name string) (*notebook.NotebookServer, error) {
	return r.servers[r.key(projectID, name)], nil
}
func (r *fakeNotebookRepo) GetByVolumeID(_ context.Context, projectID, volumeID string) (*notebook.NotebookServer, error) {
	for _, nb := range r.servers {
		if nb.ProjectID == projectID && nb.VolumeID == volumeID {
			return nb, nil
		}
	}
	return nil, nil
}
func (r *fakeNotebookRepo) ApplyStatusReport(context.Context, string, string, string, notebook.StatusReport) (string, string, error) {
	return "", "", nil
}
func (r *fakeNotebookRepo) SetRuntime(_ context.Context, rt *notebook.NotebookServer) error {
	if nb, ok := r.servers[r.key(rt.ProjectID, rt.Name)]; ok {
		nb.RuntimeID, nb.WorkDir, nb.Endpoint, nb.Token = rt.RuntimeID, rt.WorkDir, rt.Endpoint, rt.Token
	}
	return nil
}
func (r *fakeNotebookRepo) SetStatus(_ context.Context, projectID, name, status, _ string) error {
	if nb, ok := r.servers[r.key(projectID, name)]; ok {
		nb.Status = status
	}
	return nil
}
func (r *fakeNotebookRepo) MarkStopping(_ context.Context, projectID, name string) error {
	if nb, ok := r.servers[r.key(projectID, name)]; ok && (nb.Status == notebook.StatusRunning || nb.Status == notebook.StatusStarting || nb.Status == notebook.StatusProvisioning) {
		nb.Status = notebook.StatusStopping
	}
	return nil
}
func (r *fakeNotebookRepo) List(_ context.Context, projectID string, _, _ int) ([]*notebook.NotebookServer, error) {
	var out []*notebook.NotebookServer
	for _, nb := range r.servers {
		if nb.ProjectID == projectID {
			out = append(out, nb)
		}
	}
	return out, nil
}
func (r *fakeNotebookRepo) Delete(_ context.Context, projectID, name string) error {
	delete(r.servers, r.key(projectID, name))
	return nil
}
func (r *fakeNotebookRepo) StartRun(context.Context, string, string) error { return nil }
func (r *fakeNotebookRepo) FinishRun(context.Context, string, string, string, string) (bool, error) {
	return false, nil
}
func (r *fakeNotebookRepo) ListHistory(context.Context, string, history.Filter) ([]*notebook.NotebookHistory, error) {
	return nil, nil
}
func (r *fakeNotebookRepo) CountHistory(context.Context, string, history.Filter) (int, error) {
	return 0, nil
}
func (r *fakeNotebookRepo) PurgeHistoryBefore(context.Context, time.Time) (int64, error) {
	return 0, nil
}

type fakeVolumeRepo struct {
	volumes    map[string]*notebook.NotebookVolume
	deprovOK   []string
	deletedIDs []string
}

func newFakeVolumeRepo(vols ...*notebook.NotebookVolume) *fakeVolumeRepo {
	m := make(map[string]*notebook.NotebookVolume, len(vols))
	for _, v := range vols {
		m[v.ID] = v
	}
	return &fakeVolumeRepo{volumes: m}
}
func (r *fakeVolumeRepo) Create(_ context.Context, v *notebook.NotebookVolume) error {
	r.volumes[v.ID] = v
	return nil
}
func (r *fakeVolumeRepo) Get(_ context.Context, projectID, id string) (*notebook.NotebookVolume, error) {
	if v := r.volumes[id]; v != nil && v.ProjectID == projectID {
		return v, nil
	}
	return nil, nil
}
func (r *fakeVolumeRepo) List(_ context.Context, projectID string, _, _ int) ([]*notebook.NotebookVolume, error) {
	var out []*notebook.NotebookVolume
	for _, v := range r.volumes {
		if v.ProjectID == projectID {
			out = append(out, v)
		}
	}
	return out, nil
}
func (r *fakeVolumeRepo) Count(_ context.Context, projectID string) (int, error) {
	n := 0
	for _, v := range r.volumes {
		if v.ProjectID == projectID {
			n++
		}
	}
	return n, nil
}
func (r *fakeVolumeRepo) SetWorkDir(_ context.Context, _, id, workDir string) error {
	if v, ok := r.volumes[id]; ok {
		v.WorkDir = workDir
	}
	return nil
}
func (r *fakeVolumeRepo) SetRuntimeID(_ context.Context, _, id, runtimeID string) error {
	if v, ok := r.volumes[id]; ok {
		v.RuntimeID = runtimeID
	}
	return nil
}
func (r *fakeVolumeRepo) SetStatus(_ context.Context, _, id, status string) error {
	if v, ok := r.volumes[id]; ok {
		v.Status = status
	}
	return nil
}
func (r *fakeVolumeRepo) Delete(_ context.Context, _, id string) error {
	r.deletedIDs = append(r.deletedIDs, id)
	delete(r.volumes, id)
	return nil
}

type fakeNotebookDriver struct {
	stopErr error
}

func (d *fakeNotebookDriver) ProvisionVolume(context.Context, *notebook.NotebookVolume, notebook.Notebook) error {
	return nil
}
func (d *fakeNotebookDriver) Start(context.Context, notebook.Notebook, *notebook.NotebookVolume, string) (*notebook.NotebookServer, error) {
	return nil, errors.New("not implemented")
}
func (d *fakeNotebookDriver) Stop(context.Context, *notebook.NotebookServer) error { return d.stopErr }
func (d *fakeNotebookDriver) DeprovisionVolume(context.Context, *notebook.NotebookVolume) error {
	return nil
}

// ---- serving fakes ----

type fakeServiceRepo struct {
	services   map[string]*serving.Service
	listCalled bool
}

func newFakeServiceRepo(svcs ...*serving.Service) *fakeServiceRepo {
	m := make(map[string]*serving.Service, len(svcs))
	for _, s := range svcs {
		m[s.ProjectID+"/"+s.Name] = s
	}
	return &fakeServiceRepo{services: m}
}
func (r *fakeServiceRepo) key(projectID, name string) string { return projectID + "/" + name }
func (r *fakeServiceRepo) Create(_ context.Context, svc *serving.Service) error {
	r.services[r.key(svc.ProjectID, svc.Name)] = svc
	return nil
}
func (r *fakeServiceRepo) Get(_ context.Context, projectID, name string) (*serving.Service, error) {
	return r.services[r.key(projectID, name)], nil
}
func (r *fakeServiceRepo) Update(_ context.Context, svc *serving.Service) error {
	r.services[r.key(svc.ProjectID, svc.Name)] = svc
	return nil
}
func (r *fakeServiceRepo) Upsert(_ context.Context, svc *serving.Service) error {
	r.services[r.key(svc.ProjectID, svc.Name)] = svc
	return nil
}
func (r *fakeServiceRepo) SetStatus(_ context.Context, projectID, name, status, _ string) error {
	if s, ok := r.services[r.key(projectID, name)]; ok {
		s.Status = status
	}
	return nil
}
func (r *fakeServiceRepo) SetStatusEndpoint(_ context.Context, projectID, name, status, _, endpoint string) error {
	if s, ok := r.services[r.key(projectID, name)]; ok {
		s.Status = status
		s.Endpoint = endpoint
	}
	return nil
}
func (r *fakeServiceRepo) SetRuntime(context.Context, *serving.Service) error { return nil }
func (r *fakeServiceRepo) List(_ context.Context, projectID string, _, _ int) ([]*serving.Service, error) {
	r.listCalled = true
	var out []*serving.Service
	for _, s := range r.services {
		if s.ProjectID == projectID {
			out = append(out, s)
		}
	}
	return out, nil
}
func (r *fakeServiceRepo) Count(_ context.Context, projectID string) (int, error) {
	n := 0
	for _, s := range r.services {
		if s.ProjectID == projectID {
			n++
		}
	}
	return n, nil
}
func (r *fakeServiceRepo) Delete(_ context.Context, projectID, name string) error {
	delete(r.services, r.key(projectID, name))
	return nil
}
func (r *fakeServiceRepo) AppendHistory(context.Context, *serving.Service) error { return nil }
func (r *fakeServiceRepo) ListHistory(context.Context, string, history.Filter) ([]*serving.ServiceHistory, error) {
	return nil, nil
}
func (r *fakeServiceRepo) CountHistory(context.Context, string, history.Filter) (int, error) {
	return 0, nil
}
func (r *fakeServiceRepo) PurgeHistoryBefore(context.Context, time.Time) (int64, error) {
	return 0, nil
}

type fakeServiceDriver struct {
	stopErr error
}

func (d *fakeServiceDriver) ValidateSpec(serving.ModelService) error { return nil }

func (d *fakeServiceDriver) Deploy(context.Context, serving.ModelService, serving.ResolvedModel, string) (*serving.Service, error) {
	return nil, errors.New("not implemented")
}
func (d *fakeServiceDriver) Stop(context.Context, *serving.Service) error { return d.stopErr }

// ---- run fakes ----

type fakeRunRepo struct {
	runs            map[string]*run.Run
	finalizedStatus map[string]string
}

func newFakeRunRepo(runs ...*run.Run) *fakeRunRepo {
	m := make(map[string]*run.Run, len(runs))
	for _, r := range runs {
		m[r.ID] = r
	}
	return &fakeRunRepo{runs: m, finalizedStatus: map[string]string{}}
}
func (r *fakeRunRepo) Create(context.Context, *run.Run) error                { return nil }
func (r *fakeRunRepo) Get(_ context.Context, _, id string) (*run.Run, error) { return r.runs[id], nil }
func (r *fakeRunRepo) List(_ context.Context, projectID string, _ run.RunFilter) ([]*run.Run, error) {
	var out []*run.Run
	for _, rn := range r.runs {
		if rn.ProjectID == projectID {
			out = append(out, rn)
		}
	}
	return out, nil
}
func (r *fakeRunRepo) Count(context.Context, string, run.RunFilter) (int, error) {
	return len(r.runs), nil
}
func (r *fakeRunRepo) ListExperiments(context.Context, string, run.ExperimentFilter) ([]run.ExperimentSummary, int, error) {
	return nil, 0, nil
}
func (r *fakeRunRepo) UpdateStatus(_ context.Context, _, id, status string, _ *time.Time) error {
	if rn, ok := r.runs[id]; ok {
		rn.Status = status
	}
	return nil
}
func (r *fakeRunRepo) FinalizeStatusCAS(_ context.Context, _, id, to string, _ *time.Time) (bool, error) {
	rn, ok := r.runs[id]
	if !ok {
		return false, nil
	}
	if rn.Status == run.StatusSuccess || rn.Status == run.StatusFailed || rn.Status == run.StatusCanceled {
		return false, nil
	}
	rn.Status = to
	r.finalizedStatus[id] = to
	return true, nil
}
func (r *fakeRunRepo) MarkRunning(context.Context, string, string, time.Time) error { return nil }
func (r *fakeRunRepo) Delete(_ context.Context, _, id string) error {
	delete(r.runs, id)
	return nil
}
func (r *fakeRunRepo) GetLatestSuccessful(context.Context, string, string) (*run.Run, error) {
	return nil, nil
}
func (r *fakeRunRepo) ListTerminalBefore(context.Context, string, time.Time) ([]*run.Run, error) {
	return nil, nil
}

type fakeStepRepo struct{}

func (fakeStepRepo) Upsert(context.Context, *run.Step) error                   { return nil }
func (fakeStepRepo) UpsertCAS(context.Context, *run.Step) (bool, error)        { return true, nil }
func (fakeStepRepo) List(context.Context, string, string) ([]*run.Step, error) { return nil, nil }
func (fakeStepRepo) ListByRuns(context.Context, string, []string) (map[string][]*run.Step, error) {
	return nil, nil
}
func (fakeStepRepo) DeleteByRun(context.Context, string, string) error { return nil }

type fakeRunDeleter struct {
	deletedIDs []string
}

func (d *fakeRunDeleter) DeleteRun(_ context.Context, _, id string) error {
	d.deletedIDs = append(d.deletedIDs, id)
	return nil
}
func (d *fakeRunDeleter) DeleteRuns(_ context.Context, _ string, ids []string) error {
	d.deletedIDs = append(d.deletedIDs, ids...)
	return nil
}

func newTestRunlifecycleManager(runRepo run.Repository, deleter runlifecycle.RunDeleter) *runlifecycle.Manager {
	q := queue.NewQueue(context.Background(), runRepo, fakeStepRepo{})
	return runlifecycle.New(runlifecycle.Deps{
		RunRepo:         runRepo,
		StepRepo:        fakeStepRepo{},
		RunDeleter:      deleter,
		Queue:           q,
		DeleteArtifacts: func(context.Context, storage.Store, string, string) error { return nil },
		DeleteWorkspace: func(string, string, string) error { return nil },
	})
}

// ---- viewer fakes ----

type fakeViewerRepo struct {
	viewers map[string]*viewer.Viewer
}

func newFakeViewerRepo(vs ...*viewer.Viewer) *fakeViewerRepo {
	m := make(map[string]*viewer.Viewer, len(vs))
	for _, v := range vs {
		m[v.ID] = v
	}
	return &fakeViewerRepo{viewers: m}
}
func (r *fakeViewerRepo) Create(_ context.Context, v *viewer.Viewer) error {
	r.viewers[v.ID] = v
	return nil
}
func (r *fakeViewerRepo) Get(_ context.Context, projectID, id string) (*viewer.Viewer, error) {
	if v := r.viewers[id]; v != nil && v.ProjectID == projectID {
		return v, nil
	}
	return nil, nil
}
func (r *fakeViewerRepo) List(_ context.Context, projectID string) ([]*viewer.Viewer, error) {
	var out []*viewer.Viewer
	for _, v := range r.viewers {
		if v.ProjectID == projectID {
			out = append(out, v)
		}
	}
	return out, nil
}
func (r *fakeViewerRepo) FindRunning(context.Context, string, string, string, string, string) (*viewer.Viewer, error) {
	return nil, nil
}
func (r *fakeViewerRepo) UpdateStatus(context.Context, string, string, viewer.Status, string, int, string) error {
	return nil
}
func (r *fakeViewerRepo) ListExpired(context.Context) ([]*viewer.Viewer, error) { return nil, nil }
func (r *fakeViewerRepo) MarkStaleFailed(context.Context) error                 { return nil }
func (r *fakeViewerRepo) Delete(_ context.Context, projectID, id string) error {
	if v := r.viewers[id]; v != nil && v.ProjectID == projectID {
		delete(r.viewers, id)
	}
	return nil
}

type fakeViewerDriver struct{ stopped []string }

func (d *fakeViewerDriver) Type() string { return "fake" }
func (d *fakeViewerDriver) Start(context.Context, *viewer.Viewer, string) error {
	return nil
}
func (d *fakeViewerDriver) Stop(_ context.Context, v *viewer.Viewer) error {
	d.stopped = append(d.stopped, v.ID)
	return nil
}

// testDeps fills every dependency d leaves unset with an empty fake, so a
// test sets only the parts it exercises.
func testDeps(d Deps) Deps {
	if d.Store == nil {
		d.Store = storage.NewMemStore()
	}
	if d.RunRepo == nil {
		d.RunRepo = newFakeRunRepo()
	}
	if d.Runs == nil {
		d.Runs = newTestRunlifecycleManager(d.RunRepo, &fakeRunDeleter{})
	}
	if d.NotebookRepo == nil {
		d.NotebookRepo = newFakeNotebookRepo()
	}
	if d.Volumes == nil {
		d.Volumes = newFakeVolumeRepo()
	}
	if d.Notebooks == nil {
		d.Notebooks = notebook.New(d.NotebookRepo, d.Volumes, &fakeNotebookDriver{})
	}
	if d.ServiceRepo == nil {
		d.ServiceRepo = newFakeServiceRepo()
	}
	if d.Services == nil {
		d.Services = serving.New(d.ServiceRepo, &fakeServiceDriver{})
	}
	if d.Viewers == nil {
		d.Viewers = viewer.NewManager(newFakeViewerRepo(), d.RunRepo, d.Store)
	}
	return d
}

// ---- tests ----

func TestCleanupNotebooksDeletesRunningNotebookAndPurgesReleasedVolume(t *testing.T) {
	const projectID = "proj-a"
	nbRepo := newFakeNotebookRepo(&notebook.NotebookServer{
		ProjectID: projectID, Name: "nb1", Status: notebook.StatusRunning, VolumeID: "vol-1",
	})
	volRepo := newFakeVolumeRepo(&notebook.NotebookVolume{
		ProjectID: projectID, ID: "vol-1", Status: notebook.VolumeStatusReleased,
	})
	driver := &fakeNotebookDriver{}
	nbMgr := notebook.New(nbRepo, volRepo, driver)

	d := testDeps(Deps{Notebooks: nbMgr, NotebookRepo: nbRepo, Volumes: volRepo})
	if err := d.CleanupLiveResources(context.Background(), projectID); err != nil {
		t.Fatalf("CleanupLiveResources() error: %v", err)
	}
	if got, _ := nbRepo.Get(context.Background(), projectID, "nb1"); got != nil {
		t.Fatalf("notebook not deleted: %+v", got)
	}
	if len(volRepo.deletedIDs) != 1 || volRepo.deletedIDs[0] != "vol-1" {
		t.Fatalf("volume not purged: deletedIDs=%v", volRepo.deletedIDs)
	}
}

func TestCleanupNotebooksAbortsOnDriverStopFailure(t *testing.T) {
	const projectID = "proj-a"
	nbRepo := newFakeNotebookRepo(&notebook.NotebookServer{
		ProjectID: projectID, Name: "nb1", Status: notebook.StatusRunning,
	})
	volRepo := newFakeVolumeRepo()
	stopErr := errors.New("driver unavailable")
	nbMgr := notebook.New(nbRepo, volRepo, &fakeNotebookDriver{stopErr: stopErr})
	svcRepo := newFakeServiceRepo(&serving.Service{ProjectID: projectID, Name: "svc1", Status: serving.StatusRunning})
	svcMgr := serving.New(svcRepo, &fakeServiceDriver{})

	d := testDeps(Deps{Notebooks: nbMgr, NotebookRepo: nbRepo, Volumes: volRepo, Services: svcMgr, ServiceRepo: svcRepo})
	err := d.CleanupLiveResources(context.Background(), projectID)
	if err == nil || !errors.Is(err, stopErr) {
		t.Fatalf("CleanupLiveResources() error = %v, want wrapping %v", err, stopErr)
	}
	if got, _ := nbRepo.Get(context.Background(), projectID, "nb1"); got == nil {
		t.Fatal("notebook was deleted despite driver.Stop failure")
	}
	if svcRepo.listCalled {
		t.Fatal("service cleanup ran after notebook cleanup aborted")
	}
	if got, _ := svcRepo.Get(context.Background(), projectID, "svc1"); got == nil {
		t.Fatal("service was deleted despite cleanup aborting before it ran")
	}
}

func TestCleanupServicesDeletesRunningService(t *testing.T) {
	const projectID = "proj-a"
	svcRepo := newFakeServiceRepo(&serving.Service{ProjectID: projectID, Name: "svc1", Status: serving.StatusRunning})
	svcMgr := serving.New(svcRepo, &fakeServiceDriver{})

	d := testDeps(Deps{Services: svcMgr, ServiceRepo: svcRepo})
	if err := d.CleanupLiveResources(context.Background(), projectID); err != nil {
		t.Fatalf("CleanupLiveResources() error: %v", err)
	}
	if got, _ := svcRepo.Get(context.Background(), projectID, "svc1"); got != nil {
		t.Fatalf("service not deleted: %+v", got)
	}
}

func TestCleanupServicesAbortsOnDriverStopFailure(t *testing.T) {
	const projectID = "proj-a"
	stopErr := errors.New("driver unavailable")
	svcRepo := newFakeServiceRepo(&serving.Service{ProjectID: projectID, Name: "svc1", Status: serving.StatusRunning})
	svcMgr := serving.New(svcRepo, &fakeServiceDriver{stopErr: stopErr})

	d := testDeps(Deps{Services: svcMgr, ServiceRepo: svcRepo})
	err := d.CleanupLiveResources(context.Background(), projectID)
	if err == nil || !errors.Is(err, stopErr) {
		t.Fatalf("CleanupLiveResources() error = %v, want wrapping %v", err, stopErr)
	}
	if got, _ := svcRepo.Get(context.Background(), projectID, "svc1"); got == nil {
		t.Fatal("service was deleted despite driver.Stop failure")
	}
}

// Project delete cancels live runs and deletes no run itself: the project
// row's delete cascades the rows, and RemoveStorage removes the objects.
func TestCleanupRunsCancelsNonTerminalAndDeletesNone(t *testing.T) {
	const projectID = "proj-a"
	runRepo := newFakeRunRepo(
		&run.Run{ID: "run-running", ProjectID: projectID, Status: run.StatusRunning},
		&run.Run{ID: "run-scheduled", ProjectID: projectID, Status: run.StatusScheduled},
		&run.Run{ID: "run-done", ProjectID: projectID, Status: run.StatusSuccess},
	)
	deleter := &fakeRunDeleter{}
	mgr := newTestRunlifecycleManager(runRepo, deleter)

	d := testDeps(Deps{Runs: mgr, RunRepo: runRepo})
	if err := d.CleanupLiveResources(context.Background(), projectID); err != nil {
		t.Fatalf("CleanupLiveResources() error: %v", err)
	}

	if runRepo.finalizedStatus["run-running"] != run.StatusCanceled {
		t.Fatalf("run-running finalized status = %q, want canceled", runRepo.finalizedStatus["run-running"])
	}
	if runRepo.finalizedStatus["run-scheduled"] != run.StatusCanceled {
		t.Fatalf("run-scheduled finalized status = %q, want canceled", runRepo.finalizedStatus["run-scheduled"])
	}
	if _, ok := runRepo.finalizedStatus["run-done"]; ok {
		t.Fatal("already-terminal run was canceled")
	}
	if len(deleter.deletedIDs) != 0 || len(runRepo.runs) != 3 {
		t.Fatalf("cleanup deleted runs: deleted=%v remaining=%d", deleter.deletedIDs, len(runRepo.runs))
	}
}

// A10: project delete stops the project's viewers and removes their rows;
// another project's viewer stays.
func TestCleanupStopsProjectViewers(t *testing.T) {
	const projectID = "proj-a"
	repo := newFakeViewerRepo(
		&viewer.Viewer{ID: "v-a", ProjectID: projectID, Type: "fake", Status: viewer.StatusRunning},
		&viewer.Viewer{ID: "v-b", ProjectID: "proj-b", Type: "fake", Status: viewer.StatusRunning},
	)
	driver := &fakeViewerDriver{}
	runRepo := newFakeRunRepo()
	viewers := viewer.NewManager(repo, runRepo, storage.NewMemStore())
	viewers.RegisterDriver(driver)

	d := testDeps(Deps{RunRepo: runRepo, Viewers: viewers})
	if err := d.CleanupLiveResources(context.Background(), projectID); err != nil {
		t.Fatalf("CleanupLiveResources() error: %v", err)
	}
	if len(driver.stopped) != 1 || driver.stopped[0] != "v-a" {
		t.Fatalf("stopped viewers = %v, want [v-a]", driver.stopped)
	}
	if _, ok := repo.viewers["v-a"]; ok {
		t.Fatal("project viewer row survived")
	}
	if _, ok := repo.viewers["v-b"]; !ok {
		t.Fatal("another project's viewer was removed")
	}
}

// Project delete removes everything under projects/<p>/ — every upload's
// files, including those of a request that never wrote its row — and the
// project's work and cache directories, and leaves another project alone.
func TestRemoveStorageDeletesTheProjectPrefixes(t *testing.T) {
	ctx := context.Background()
	store := storage.NewMemStore()
	for _, key := range []string{
		objectkey.Upload("proj-a", "u1") + "weights.bin",
		objectkey.Upload("proj-a", "orphan") + "dir/w.bin",
		objectkey.Snapshot("proj-a", "snap-1") + "main.py",
		objectkey.Artifact("proj-a", "run-1", "train", "model") + "/w.bin",
		objectkey.Upload("proj-ab", "u2") + "weights.bin",
	} {
		if err := store.Put(ctx, key, strings.NewReader("x"), -1); err != nil {
			t.Fatal(err)
		}
	}
	outputDir := t.TempDir()
	var kept []string
	for _, root := range []string{objectkey.WorkRoot(outputDir), objectkey.CacheRoot(outputDir)} {
		for _, p := range []string{"proj-a", "proj-ab"} {
			dir := objectkey.LocalPath(root, objectkey.Run(p, "run-1"))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if p == "proj-ab" {
				kept = append(kept, dir)
			}
		}
	}

	if err := (Deps{Store: store, OutputDir: outputDir}).RemoveStorage(ctx, "proj-a"); err != nil {
		t.Fatalf("RemoveStorage() error: %v", err)
	}
	if objs, err := store.List(ctx, objectkey.Project("proj-a"), ""); err != nil || len(objs) != 0 {
		t.Fatalf("proj-a objects after cleanup = %#v, %v", objs, err)
	}
	if objs, err := store.List(ctx, objectkey.Project("proj-ab"), ""); err != nil || len(objs) != 1 {
		t.Fatalf("proj-ab objects after cleanup = %#v, %v; want untouched", objs, err)
	}
	for _, root := range []string{objectkey.WorkRoot(outputDir), objectkey.CacheRoot(outputDir)} {
		if _, err := os.Stat(objectkey.LocalPath(root, objectkey.Project("proj-a"))); !os.IsNotExist(err) {
			t.Fatalf("proj-a directory under %s survived: %v", root, err)
		}
	}
	for _, dir := range kept {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("another project's directory %s removed: %v", dir, err)
		}
	}
}

func (r *fakeNotebookRepo) Count(ctx context.Context, projectID string) (int, error) {
	items, err := r.List(ctx, projectID, 0, 0)
	return len(items), err
}

func (d *fakeNotebookDriver) Remove(context.Context, *notebook.NotebookServer) error { return nil }

func (d *fakeNotebookDriver) ValidateSpec(notebook.Notebook) error { return nil }

func (d *fakeNotebookDriver) ValidateNewVolume(notebook.Notebook) error { return nil }
