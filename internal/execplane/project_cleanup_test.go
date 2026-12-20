package execplane

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/storage"
	"github.com/loykin/piper/internal/template"
	"github.com/loykin/piper/internal/upload"
	"github.com/loykin/piper/internal/viewer"
)

// -- minimal project.Repository fake --

type cleanupTestProjectRepo struct {
	projects map[string]*project.Project
}

func newCleanupTestProjectRepo(projects ...*project.Project) *cleanupTestProjectRepo {
	m := make(map[string]*project.Project, len(projects))
	for _, p := range projects {
		m[p.ID] = p
	}
	return &cleanupTestProjectRepo{projects: m}
}
func (r *cleanupTestProjectRepo) Create(_ context.Context, p *project.Project) error {
	r.projects[p.ID] = p
	return nil
}
func (r *cleanupTestProjectRepo) Get(_ context.Context, id string) (*project.Project, error) {
	return r.projects[id], nil
}
func (r *cleanupTestProjectRepo) List(_ context.Context) ([]*project.Project, error) {
	out := make([]*project.Project, 0, len(r.projects))
	for _, p := range r.projects {
		out = append(out, p)
	}
	return out, nil
}
func (r *cleanupTestProjectRepo) Delete(_ context.Context, id string) error {
	delete(r.projects, id)
	return nil
}

// -- minimal notebook fakes --

type cleanupTestNotebookRepo struct {
	servers map[string]*notebook.NotebookServer
}

func newCleanupTestNotebookRepo(servers ...*notebook.NotebookServer) *cleanupTestNotebookRepo {
	m := make(map[string]*notebook.NotebookServer, len(servers))
	for _, nb := range servers {
		m[nb.ProjectID+"/"+nb.Name] = nb
	}
	return &cleanupTestNotebookRepo{servers: m}
}
func (r *cleanupTestNotebookRepo) key(projectID, name string) string { return projectID + "/" + name }
func (r *cleanupTestNotebookRepo) Create(_ context.Context, nb *notebook.NotebookServer) error {
	r.servers[r.key(nb.ProjectID, nb.Name)] = nb
	return nil
}
func (r *cleanupTestNotebookRepo) Get(_ context.Context, projectID, name string) (*notebook.NotebookServer, error) {
	return r.servers[r.key(projectID, name)], nil
}
func (r *cleanupTestNotebookRepo) GetByVolumeID(_ context.Context, projectID, volumeID string) (*notebook.NotebookServer, error) {
	for _, nb := range r.servers {
		if nb.ProjectID == projectID && nb.VolumeID == volumeID {
			return nb, nil
		}
	}
	return nil, nil
}
func (r *cleanupTestNotebookRepo) ApplyStatusReport(context.Context, string, string, string, notebook.StatusReport) (string, string, error) {
	return "", "", nil
}
func (r *cleanupTestNotebookRepo) SetRuntime(_ context.Context, rt *notebook.NotebookServer) error {
	if nb, ok := r.servers[r.key(rt.ProjectID, rt.Name)]; ok {
		nb.RuntimeID, nb.WorkDir, nb.Endpoint, nb.Token = rt.RuntimeID, rt.WorkDir, rt.Endpoint, rt.Token
	}
	return nil
}
func (r *cleanupTestNotebookRepo) SetStatus(_ context.Context, projectID, name, status, _ string) error {
	if nb, ok := r.servers[r.key(projectID, name)]; ok {
		nb.Status = status
	}
	return nil
}
func (r *cleanupTestNotebookRepo) MarkStopping(context.Context, string, string) error { return nil }
func (r *cleanupTestNotebookRepo) List(_ context.Context, projectID string, _, _ int) ([]*notebook.NotebookServer, error) {
	var out []*notebook.NotebookServer
	for _, nb := range r.servers {
		if nb.ProjectID == projectID {
			out = append(out, nb)
		}
	}
	return out, nil
}
func (r *cleanupTestNotebookRepo) Delete(_ context.Context, projectID, name string) error {
	delete(r.servers, r.key(projectID, name))
	return nil
}
func (r *cleanupTestNotebookRepo) StartRun(context.Context, string, string) error { return nil }
func (r *cleanupTestNotebookRepo) FinishRun(context.Context, string, string, string, string) (bool, error) {
	return false, nil
}
func (r *cleanupTestNotebookRepo) ListHistory(context.Context, string, history.Filter) ([]*notebook.NotebookHistory, error) {
	return nil, nil
}
func (r *cleanupTestNotebookRepo) CountHistory(context.Context, string, history.Filter) (int, error) {
	return 0, nil
}
func (r *cleanupTestNotebookRepo) PurgeHistoryBefore(context.Context, time.Time) (int64, error) {
	return 0, nil
}

type cleanupTestVolumeRepo struct {
	volumes map[string]*notebook.NotebookVolume
}

func newCleanupTestVolumeRepo() *cleanupTestVolumeRepo {
	return &cleanupTestVolumeRepo{volumes: map[string]*notebook.NotebookVolume{}}
}
func (r *cleanupTestVolumeRepo) Create(_ context.Context, v *notebook.NotebookVolume) error {
	r.volumes[v.ID] = v
	return nil
}
func (r *cleanupTestVolumeRepo) Get(_ context.Context, _, id string) (*notebook.NotebookVolume, error) {
	return r.volumes[id], nil
}
func (r *cleanupTestVolumeRepo) List(_ context.Context, projectID string, _, _ int) ([]*notebook.NotebookVolume, error) {
	var out []*notebook.NotebookVolume
	for _, v := range r.volumes {
		if v.ProjectID == projectID {
			out = append(out, v)
		}
	}
	return out, nil
}
func (r *cleanupTestVolumeRepo) Count(_ context.Context, projectID string) (int, error) {
	n := 0
	for _, v := range r.volumes {
		if v.ProjectID == projectID {
			n++
		}
	}
	return n, nil
}
func (r *cleanupTestVolumeRepo) SetWorkDir(_ context.Context, _, id, workDir string) error {
	if v, ok := r.volumes[id]; ok {
		v.WorkDir = workDir
	}
	return nil
}
func (r *cleanupTestVolumeRepo) SetRuntimeID(_ context.Context, _, id, runtimeID string) error {
	if v, ok := r.volumes[id]; ok {
		v.RuntimeID = runtimeID
	}
	return nil
}
func (r *cleanupTestVolumeRepo) SetStatus(_ context.Context, _, id, status string) error {
	if v, ok := r.volumes[id]; ok {
		v.Status = status
	}
	return nil
}
func (r *cleanupTestVolumeRepo) Delete(_ context.Context, _, id string) error {
	delete(r.volumes, id)
	return nil
}

type cleanupTestNotebookDriver struct {
	stopErr error
}

func (d *cleanupTestNotebookDriver) ProvisionVolume(context.Context, *notebook.NotebookVolume, notebook.Notebook) error {
	return nil
}
func (d *cleanupTestNotebookDriver) Start(context.Context, notebook.Notebook, *notebook.NotebookVolume, string) (*notebook.NotebookServer, error) {
	return nil, errors.New("not implemented")
}
func (d *cleanupTestNotebookDriver) Stop(context.Context, *notebook.NotebookServer) error {
	return d.stopErr
}
func (d *cleanupTestNotebookDriver) DeprovisionVolume(context.Context, *notebook.NotebookVolume) error {
	return nil
}

// -- minimal serving fakes --

type cleanupTestServiceRepo struct {
	services   map[string]*serving.Service
	listCalled bool
}

func newCleanupTestServiceRepo(svcs ...*serving.Service) *cleanupTestServiceRepo {
	m := make(map[string]*serving.Service, len(svcs))
	for _, s := range svcs {
		m[s.ProjectID+"/"+s.Name] = s
	}
	return &cleanupTestServiceRepo{services: m}
}
func (r *cleanupTestServiceRepo) key(projectID, name string) string { return projectID + "/" + name }
func (r *cleanupTestServiceRepo) Create(_ context.Context, svc *serving.Service) error {
	r.services[r.key(svc.ProjectID, svc.Name)] = svc
	return nil
}
func (r *cleanupTestServiceRepo) Get(_ context.Context, projectID, name string) (*serving.Service, error) {
	return r.services[r.key(projectID, name)], nil
}
func (r *cleanupTestServiceRepo) Update(_ context.Context, svc *serving.Service) error {
	r.services[r.key(svc.ProjectID, svc.Name)] = svc
	return nil
}
func (r *cleanupTestServiceRepo) Upsert(_ context.Context, svc *serving.Service) error {
	r.services[r.key(svc.ProjectID, svc.Name)] = svc
	return nil
}
func (r *cleanupTestServiceRepo) SetStatus(_ context.Context, projectID, name, status, _ string) error {
	if s, ok := r.services[r.key(projectID, name)]; ok {
		s.Status = status
	}
	return nil
}
func (r *cleanupTestServiceRepo) SetStatusEndpoint(_ context.Context, projectID, name, status, _, endpoint string) error {
	if s, ok := r.services[r.key(projectID, name)]; ok {
		s.Status = status
		s.Endpoint = endpoint
	}
	return nil
}
func (r *cleanupTestServiceRepo) SetRuntime(context.Context, *serving.Service) error { return nil }
func (r *cleanupTestServiceRepo) List(_ context.Context, projectID string, _, _ int) ([]*serving.Service, error) {
	r.listCalled = true
	var out []*serving.Service
	for _, s := range r.services {
		if s.ProjectID == projectID {
			out = append(out, s)
		}
	}
	return out, nil
}
func (r *cleanupTestServiceRepo) Count(_ context.Context, projectID string) (int, error) {
	n := 0
	for _, s := range r.services {
		if s.ProjectID == projectID {
			n++
		}
	}
	return n, nil
}
func (r *cleanupTestServiceRepo) Delete(_ context.Context, projectID, name string) error {
	delete(r.services, r.key(projectID, name))
	return nil
}
func (r *cleanupTestServiceRepo) AppendHistory(context.Context, *serving.Service) error { return nil }
func (r *cleanupTestServiceRepo) ListHistory(context.Context, string, history.Filter) ([]*serving.ServiceHistory, error) {
	return nil, nil
}
func (r *cleanupTestServiceRepo) CountHistory(context.Context, string, history.Filter) (int, error) {
	return 0, nil
}
func (r *cleanupTestServiceRepo) PurgeHistoryBefore(context.Context, time.Time) (int64, error) {
	return 0, nil
}

type cleanupTestServiceDriver struct{}

func (d *cleanupTestServiceDriver) ValidateSpec(serving.ModelService) error { return nil }

func (d *cleanupTestServiceDriver) Deploy(context.Context, serving.ModelService, serving.ResolvedModel, string) (*serving.Service, error) {
	return nil, errors.New("not implemented")
}
func (d *cleanupTestServiceDriver) Stop(context.Context, *serving.Service) error { return nil }

// TestProjectDeleteAbortsWhenNotebookCleanupFails proves BE-1's finalizer
// contract end to end through the real HTTP DELETE /projects/:project_id
// endpoint (internal/project.Handler.delete): when the BeforeDelete hook's
// resource cleanup fails (here, a notebook's driver.Stop erroring), the
// handler converts the error to a 503, the delete never reaches
// repo.Delete, and every resource cleanup did or didn't touch stays
// consistent with that: the project row survives, the notebook row survives
// (notebook.Manager.Delete aborts before its own repo.Delete), and service
// cleanup — ordered after notebook cleanup — never even runs.
func TestProjectDeleteAbortsWhenNotebookCleanupFails(t *testing.T) {
	const projectID = "proj-with-live-notebook"

	projectRepo := newCleanupTestProjectRepo(
		&project.Project{ID: project.DefaultID, Name: "default"},
		&project.Project{ID: projectID, Name: projectID},
	)

	nbRepo := newCleanupTestNotebookRepo(&notebook.NotebookServer{
		ProjectID: projectID, Name: "live-nb", Status: notebook.StatusRunning,
	})
	volRepo := newCleanupTestVolumeRepo()
	stopErr := errors.New("driver unavailable")
	nbMgr := notebook.New(nbRepo, volRepo, &cleanupTestNotebookDriver{stopErr: stopErr})

	svcRepo := newCleanupTestServiceRepo(&serving.Service{
		ProjectID: projectID, Name: "live-svc", Status: serving.StatusRunning,
	})
	svcMgr := serving.New(svcRepo, &cleanupTestServiceDriver{})

	cleanupDeps := newTestPiper(t, Config{OutputDir: t.TempDir()}).projectCleanupDeps()
	cleanupDeps.Notebooks, cleanupDeps.NotebookRepo, cleanupDeps.Volumes = nbMgr, nbRepo, volRepo
	cleanupDeps.Services, cleanupDeps.ServiceRepo = svcMgr, svcRepo

	handler := project.NewHandlerWithDirectory(projectRepo, nil, nil, nil)
	handler.WithBeforeDelete(func(ctx context.Context, value *project.Project) error {
		return cleanupDeps.CleanupLiveResources(ctx, value.ID)
	})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	handler.RegisterRoutes(r.Group("/api"))

	req := httptest.NewRequest(http.MethodDelete, "/api/projects/"+projectID, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusServiceUnavailable, rec.Body.String())
	}

	if got, _ := projectRepo.Get(context.Background(), projectID); got == nil {
		t.Fatal("project row was deleted despite failed cleanup")
	}
	if got, _ := nbRepo.Get(context.Background(), projectID, "live-nb"); got == nil {
		t.Fatal("notebook row was deleted despite driver.Stop failure")
	}
	if svcRepo.listCalled {
		t.Fatal("service cleanup ran even though notebook cleanup aborted first")
	}
	if got, _ := svcRepo.Get(context.Background(), projectID, "live-svc"); got == nil {
		t.Fatal("service row was deleted even though cleanup aborted before service cleanup ran")
	}
}

// TestProjectDeleteRemovesRowsAndPrefixes: project delete on the owning
// installation is rows + prefixes (docs/playbooks/backend/deletion.md).
// After DELETE /projects/:id the project's rows are gone through the
// foreign-key cascade (viewers included, A10: the viewer is stopped first),
// its object prefix is empty, its work and cache directories are removed,
// and another project is untouched.
func TestProjectDeleteRemovesRowsAndPrefixes(t *testing.T) {
	outputDir := t.TempDir()
	p := newTestPiper(t, Config{OutputDir: outputDir})
	p.store = storage.NewMemStore()
	ctx := context.Background()
	const gone, kept = "proj-gone", "proj-kept"
	now := time.Now().UTC()
	viewerDir := t.TempDir()

	for _, id := range []string{gone, kept} {
		if err := p.seedProject(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err := p.repos.Run.Create(ctx, &run.Run{ID: "run-1", ProjectID: id, PipelineName: "p", Status: run.StatusSuccess, StartedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := p.repos.Step.Upsert(ctx, &run.Step{ProjectID: id, RunID: "run-1", StepName: "train", Status: "success"}); err != nil {
			t.Fatal(err)
		}
		if err := p.repos.PipelineTemplate.Create(ctx, &template.Template{ProjectID: id, ID: "tpl-" + id, Name: "p", Version: 1, YAML: "metadata:\n  name: p\n", Tags: []string{}}); err != nil {
			t.Fatal(err)
		}
		if err := p.repos.Schedule.Create(ctx, &schedule.Schedule{ProjectID: id, ID: "sch-1", Name: "s", VersionID: "tpl-" + id,
			ScheduleType: "cron", CronExpr: "0 * * * *", ParamsJSON: "{}", NextRunAt: now, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := p.repos.NotebookVolume.Create(ctx, &notebook.NotebookVolume{ProjectID: id, ID: "vol-" + id, Label: "v", Status: notebook.VolumeStatusBound}); err != nil {
			t.Fatal(err)
		}
		if err := p.repos.Upload.Create(ctx, &upload.Upload{ProjectID: id, ID: "up-" + id, Name: "model", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		exp := now.Add(time.Hour)
		workDir := ""
		if id == gone {
			workDir = viewerDir
		}
		if err := p.repos.Viewer.Create(ctx, &viewer.Viewer{ID: "viewer-" + id, ProjectID: id, Type: "html", RunID: "run-1", StepName: "train", Artifact: "report",
			Status: viewer.StatusRunning, WorkDir: workDir, CreatedAt: now, UpdatedAt: now, ExpiresAt: &exp}); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{objectkey.Artifact(id, "run-1", "train", "model") + "/w.bin", objectkey.Upload(id, "up-"+id) + "w.bin", objectkey.Snapshot(id, "snap-1") + "main.py"} {
			if err := p.store.Put(ctx, key, strings.NewReader("x"), -1); err != nil {
				t.Fatal(err)
			}
		}
		for _, root := range []string{objectkey.WorkRoot(outputDir), objectkey.CacheRoot(outputDir)} {
			if err := os.MkdirAll(objectkey.LocalPath(root, objectkey.Run(id, "run-1")), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}

	rec := httptest.NewRecorder()
	p.Handler(nil).ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/projects/"+gone, nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status=%d body=%s", rec.Code, rec.Body.String())
	}

	for _, id := range []string{gone, kept} {
		want := id == kept
		r, _ := p.repos.Run.Get(ctx, id, "run-1")
		steps, _ := p.repos.Step.List(ctx, id, "run-1")
		tpl, _ := p.repos.PipelineTemplate.Get(ctx, id, "tpl-"+id)
		sc, _ := p.repos.Schedule.Get(ctx, id, "sch-1")
		vol, _ := p.repos.NotebookVolume.Get(ctx, id, "vol-"+id)
		up, _ := p.repos.Upload.GetByName(ctx, id, "model")
		v, _ := p.repos.Viewer.Get(ctx, id, "viewer-"+id)
		for name, present := range map[string]bool{
			"run": r != nil, "step": len(steps) == 1, "template": tpl != nil, "schedule": sc != nil,
			"volume": vol != nil, "upload": up != nil, "viewer": v != nil,
		} {
			if present != want {
				t.Errorf("%s %s present = %v, want %v", id, name, present, want)
			}
		}
		objs, err := p.store.List(ctx, objectkey.Project(id), "")
		if err != nil || (len(objs) == 3) != want || (len(objs) == 0) == want {
			t.Errorf("%s objects = %d, %v", id, len(objs), err)
		}
		for _, root := range []string{objectkey.WorkRoot(outputDir), objectkey.CacheRoot(outputDir)} {
			_, err := os.Stat(objectkey.LocalPath(root, objectkey.Project(id)))
			if (err == nil) != want {
				t.Errorf("%s directory under %s: stat err = %v", id, root, err)
			}
		}
	}
	if _, err := os.Stat(viewerDir); !os.IsNotExist(err) {
		t.Fatalf("stopped viewer's work dir survived: %v", err)
	}
}

func (r *cleanupTestNotebookRepo) Count(ctx context.Context, projectID string) (int, error) {
	items, err := r.List(ctx, projectID, 0, 0)
	return len(items), err
}

func (d *cleanupTestNotebookDriver) Remove(context.Context, *notebook.NotebookServer) error {
	return nil
}

func (d *cleanupTestNotebookDriver) ValidateSpec(notebook.Notebook) error { return nil }

func (d *cleanupTestNotebookDriver) ValidateNewVolume(notebook.Notebook) error { return nil }

// In the bundled process the Local Member owns the projects row and the Home
// owns the directory entry: POST /projects writes both, DELETE removes both.
func TestBundledProjectCreateAndDeleteWriteBothPlanes(t *testing.T) {
	ctx := context.Background()
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	router := p.Handler(nil)

	if rec := postProject(router, "both-planes", ""); rec.Code != http.StatusCreated {
		t.Fatalf("POST status = %d: %s", rec.Code, rec.Body.String())
	}
	if row, err := p.repos.Project.Get(ctx, "both-planes"); err != nil || row == nil {
		t.Fatalf("execution row after create = %+v, %v", row, err)
	}
	if entry, err := homeOf(p).directory.Get(ctx, "both-planes"); err != nil || entry == nil || entry.OwnerMemberID != project.LocalMemberID {
		t.Fatalf("directory entry after create = %+v, %v", entry, err)
	}
	if rec := postProject(router, "both-planes", ""); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate POST status = %d, want 409: %s", rec.Code, rec.Body.String())
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/projects/both-planes", nil))
	if rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("DELETE status = %d: %s", rec.Code, rec.Body.String())
	}
	if row, err := p.repos.Project.Get(ctx, "both-planes"); err != nil || row != nil {
		t.Fatalf("execution row after delete = %+v, %v", row, err)
	}
	if entry, err := homeOf(p).directory.Get(ctx, "both-planes"); err != nil || entry != nil {
		t.Fatalf("directory entry after delete = %+v, %v", entry, err)
	}
}
