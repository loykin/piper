package template

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/storage"
)

// Only steps that read the snapshot (local source with a path) contribute
// files to it.
func TestSnapshotPathsOnlyFromSnapshotSteps(t *testing.T) {
	pl, err := pipeline.Parse([]byte(`
apiVersion: piper/v1
kind: Pipeline
metadata:
  name: original
spec:
  steps:
    - name: prepare
      run:
        command: ["echo", "ready"]
        deps: [ignored.txt]
    - name: train
      run:
        source: local
        path: scripts/train.py
        deps: [lib/]
        command: ["python3", "$PIPER_SCRIPT_PATH"]
    - name: evaluate
      run:
        path: notebooks/evaluate.ipynb
        command: [sh, -c, 'papermill "$PIPER_SCRIPT_PATH" out.ipynb -f "$PIPER_PARAMS_FILE"']
    - name: remote
      run:
        source: git
        repo: https://example.com/r.git
        path: x.py
        command: ["python3", "$PIPER_SCRIPT_PATH"]
`))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(snapshotPaths(pl), ",")
	if got != "scripts/train.py,lib/,notebooks/evaluate.ipynb" {
		t.Fatalf("snapshotPaths = %s", got)
	}
}

type stubTemplateRepo struct {
	templates map[string]*Template
	deleteErr error
	created   []*Template
}

func (r *stubTemplateRepo) NextVersion(context.Context, string, string) (int, error) { return 1, nil }
func (r *stubTemplateRepo) Create(_ context.Context, t *Template) error {
	r.created = append(r.created, t)
	return nil
}
func (r *stubTemplateRepo) LastByPerson(context.Context, *Template) (string, error) { return "", nil }

func (r *stubTemplateRepo) VersionExists(_ context.Context, projectID, name string, version int) (bool, error) {
	for _, t := range r.templates {
		if t.ProjectID == projectID && t.Name == name && t.Version == version {
			return true, nil
		}
	}
	return false, nil
}

func (r *stubTemplateRepo) Get(_ context.Context, projectID, id string) (*Template, error) {
	t := r.templates[id]
	if t == nil || t.ProjectID != projectID {
		return nil, nil
	}
	return t, nil
}

func (r *stubTemplateRepo) List(context.Context, string, Filter) (listing.Page[*Template], error) {
	return listing.Page[*Template]{}, nil
}

func (r *stubTemplateRepo) Delete(context.Context, string, string) error { return r.deleteErr }

type stubScheduleRepo struct {
	created *schedule.Schedule
	list    []*schedule.Schedule
}

func (r *stubScheduleRepo) Create(_ context.Context, sc *schedule.Schedule) error {
	cp := *sc
	r.created = &cp
	return nil
}

func (r *stubScheduleRepo) Get(context.Context, string, string) (*schedule.Schedule, error) {
	return nil, nil
}

func (r *stubScheduleRepo) List(context.Context, string, listing.Query) (listing.Page[*schedule.Schedule], error) {
	return listing.All(r.list), nil
}

func (r *stubScheduleRepo) ListWithMaxRuns(context.Context) ([]*schedule.Schedule, error) {
	return nil, nil
}

func (r *stubScheduleRepo) ListEnabled(context.Context) ([]*schedule.Schedule, error) {
	return nil, nil
}
func (r *stubScheduleRepo) ListDue(context.Context, time.Time) ([]*schedule.Schedule, error) {
	return nil, nil
}

func (r *stubScheduleRepo) ClaimRun(context.Context, string, string, time.Time, time.Time, time.Time) (bool, error) {
	return true, nil
}

func (r *stubScheduleRepo) AdvanceNextRun(context.Context, string, string, time.Time, time.Time) (bool, error) {
	return true, nil
}

func (r *stubScheduleRepo) ClaimOneShotRun(context.Context, string, string, time.Time, time.Time) (bool, error) {
	return true, nil
}

func (r *stubScheduleRepo) FindByTemplateVersion(_ context.Context, _, versionID string) (*schedule.Schedule, error) {
	for _, sc := range r.list {
		if sc.VersionID == versionID {
			return sc, nil
		}
	}
	return nil, nil
}

func (r *stubScheduleRepo) SetEnabled(context.Context, string, string, bool) error { return nil }

func (r *stubScheduleRepo) SetMaxRuns(context.Context, string, string, int) error { return nil }

func (r *stubScheduleRepo) Delete(context.Context, string, string) error { return nil }

func TestDeployComputesCronNextRunAt(t *testing.T) {
	gin.SetMode(gin.TestMode)
	next := time.Date(2026, 6, 27, 12, 0, 0, 0, time.UTC)
	schedules := &stubScheduleRepo{}
	handler := NewHandler(HandlerDeps{
		Templates: &stubTemplateRepo{templates: map[string]*Template{
			"tpl-1": {
				ProjectID: "proj-1",
				ID:        "tpl-1",
				Name:      "daily",
				Version:   1,
				YAML:      "apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: daily\n  version: 1\nspec:\n  steps:\n    - name: s\n      run:\n        command: [\"true\"]\n",
			},
		}},
		Schedules: schedules,
		NextTime: func(expr string, from time.Time) (time.Time, error) {
			if expr != "0 2 * * *" {
				t.Fatalf("cron expr = %q", expr)
			}
			return next, nil
		},
		GenID: func() string { return "sch-1" },
	})

	router := gin.New()
	handler.RegisterRoutes(project.NewRoleRoutes(router.Group("/projects/:project_id", func(c *gin.Context) {
		ctx := project.WithContext(c.Request.Context(), project.Context{ID: "proj-1", Role: security.ProjectRoleAdmin})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})))

	body := strings.NewReader(`{"cron":"0 2 * * *","enabled":true}`)
	req := httptest.NewRequest(http.MethodPost, "/projects/proj-1/pipeline-templates/tpl-1/deploy", body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if schedules.created == nil {
		t.Fatal("schedule was not created")
	}
	if schedules.created.NextRunAt != next {
		t.Fatalf("next_run_at = %s, want %s", schedules.created.NextRunAt, next)
	}
	if schedules.created.ScheduleType != "cron" || schedules.created.CronExpr != "0 2 * * *" {
		t.Fatalf("schedule cron fields = type %q expr %q", schedules.created.ScheduleType, schedules.created.CronExpr)
	}
	// A deployed schedule references the version only; it holds no YAML.
	if schedules.created.VersionID != "tpl-1" || schedules.created.PipelineYAML != "" {
		t.Fatalf("schedule source = version %q yaml %q, want the version only", schedules.created.VersionID, schedules.created.PipelineYAML)
	}
}

// The database refuses to delete a version a schedule references
// (ErrVersionInUse); the handler answers 409 naming the schedule.
func TestDeleteRefusesVersionReferencedBySchedule(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tpl := &Template{ProjectID: "proj-1", ID: "tpl-1", Name: "daily", Version: 1}
	handler := NewHandler(HandlerDeps{
		Templates: &stubTemplateRepo{templates: map[string]*Template{"tpl-1": tpl}, deleteErr: ErrVersionInUse},
		Schedules: &stubScheduleRepo{list: []*schedule.Schedule{{Name: "via-deploy", VersionID: "tpl-1"}}},
	})
	router := gin.New()
	handler.RegisterRoutes(project.NewRoleRoutes(router.Group("/projects/:project_id", func(c *gin.Context) {
		ctx := project.WithContext(c.Request.Context(), project.Context{ID: "proj-1", Role: security.ProjectRoleAdmin})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/projects/proj-1/pipeline-templates/tpl-1", nil))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "via-deploy") {
		t.Fatalf("status = %d, body = %s; want 409 naming the schedule", rec.Code, rec.Body.String())
	}
}

type oneVolumeRepo struct {
	notebook.VolumeRepository
	vol *notebook.NotebookVolume
}

func (r oneVolumeRepo) Get(_ context.Context, projectID, id string) (*notebook.NotebookVolume, error) {
	if r.vol != nil && r.vol.ProjectID == projectID && r.vol.ID == id {
		return r.vol, nil
	}
	return nil, nil
}

// Submitting with another project's volume id must read as "volume not
// found" — not snapshot that project's files into this project's template.
func TestSubmitRejectsAnotherProjectsVolume(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(HandlerDeps{
		Service: NewService(ServiceDeps{
			Templates: &stubTemplateRepo{templates: map[string]*Template{}},
			Volumes:   oneVolumeRepo{vol: &notebook.NotebookVolume{ID: "vol-b", ProjectID: "proj-b", WorkDir: t.TempDir()}},
			Store:     store,
			Parse:     pipeline.Parse, ValidatePipeline: acceptPipeline,
		}),
	})
	router := gin.New()
	handler.RegisterRoutes(project.NewRoleRoutes(router.Group("/projects/:project_id", func(c *gin.Context) {
		ctx := project.WithContext(c.Request.Context(), project.Context{ID: "proj-a", Role: security.ProjectRoleAdmin})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})))

	yaml := "apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: steal\nspec:\n  steps:\n    - name: s\n      run:\n        source: local\n        path: secret.py\n        command: [python3, secret.py]\n"
	body, _ := json.Marshal(map[string]string{"yaml": yaml, "volume_id": "vol-b"})
	req := httptest.NewRequest(http.MethodPost, "/projects/proj-a/pipeline-templates", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
}

// A template stored before a spec field was removed must answer with a 400
// that says why, not an opaque internal error.
func TestRunRejectsStoredYAMLThatNoLongerParses(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tpl := &Template{ProjectID: "proj-1", ID: "tpl-1", Name: "old", Version: 2,
		YAML: "apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: old\nspec:\n  steps:\n    - name: s\n      run:\n        type: notebook\n        command: [\"true\"]\n"}
	handler := NewHandler(HandlerDeps{
		Templates: &stubTemplateRepo{templates: map[string]*Template{"tpl-1": tpl}},
	})
	router := gin.New()
	handler.RegisterRoutes(project.NewRoleRoutes(router.Group("/projects/:project_id", func(c *gin.Context) {
		ctx := project.WithContext(c.Request.Context(), project.Context{ID: "proj-1", Role: security.ProjectRoleAdmin})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})))
	for _, path := range []string{"run", "deploy"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/projects/proj-1/pipeline-templates/tpl-1/"+path, strings.NewReader(`{"cron":"0 2 * * *"}`))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "field type not found") {
			t.Fatalf("%s: status = %d, body = %s; want 400 naming the field", path, rec.Code, rec.Body.String())
		}
	}
}

func TestDeployRejectsParamsAgainstTheDeclaration(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tpl := &Template{ProjectID: "proj-1", ID: "tpl-1", Name: "declared", Version: 1,
		YAML: "apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: declared\nspec:\n  parameters: {lr: {type: number}}\n  steps:\n    - name: s\n      run:\n        command: [\"true\"]\n"}
	handler := NewHandler(HandlerDeps{
		Templates: &stubTemplateRepo{templates: map[string]*Template{"tpl-1": tpl}},
	})
	router := gin.New()
	handler.RegisterRoutes(project.NewRoleRoutes(router.Group("/projects/:project_id", func(c *gin.Context) {
		ctx := project.WithContext(c.Request.Context(), project.Context{ID: "proj-1", Role: security.ProjectRoleAdmin})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/projects/proj-1/pipeline-templates/tpl-1/deploy", strings.NewReader(`{"cron":"0 2 * * *","params":{"LR":1}}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "LR is not a parameter of this pipeline") {
		t.Fatalf("status = %d, body = %s; want 400 naming the parameter", rec.Code, rec.Body.String())
	}
}

type capturingTemplateRepo struct {
	stubTemplateRepo
	created *Template
}

func (r *capturingTemplateRepo) Create(_ context.Context, t *Template) error {
	r.created = t
	return nil
}

func acceptPipeline(*pipeline.Pipeline) error { return nil }

// A version the installation's runtime gate rejects is a 400 and is not
// stored.
func TestSubmitRejectsPipelineTheRuntimeRejects(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &capturingTemplateRepo{stubTemplateRepo: stubTemplateRepo{templates: map[string]*Template{}}}
	handler := NewHandler(HandlerDeps{Service: NewService(ServiceDeps{Templates: repo, Parse: pipeline.Parse, ValidatePipeline: func(*pipeline.Pipeline) error {
		return errors.New(`step "task-1": driver.docker.image is required`)
	}})})
	router := gin.New()
	handler.RegisterRoutes(project.NewRoleRoutes(router.Group("/projects/:project_id", func(c *gin.Context) {
		ctx := project.WithContext(c.Request.Context(), project.Context{ID: "proj-1", Role: security.ProjectRoleAdmin})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})))
	submitted := "apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: train\nspec:\n  steps:\n    - name: task-1\n      run:\n        command: [echo, hi]\n"
	body, _ := json.Marshal(map[string]string{"yaml": submitted})
	req := httptest.NewRequest(http.MethodPost, "/projects/proj-1/pipeline-templates", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "driver.docker.image is required") {
		t.Fatalf("status = %d: %s, want 400 with the gate's error", rec.Code, rec.Body.String())
	}
	if repo.created != nil {
		t.Fatalf("stored %+v, want nothing", repo.created)
	}
}

// Run and Sweep start runs of the version by id: the run lifecycle reads
// the version's YAML and snapshot. Regression for adversarial QA 2026-11-18
// F11 (a sweep of a notebook-volume template must run from the snapshot,
// as /run does).
func TestRunAndSweepStartFromTheVersion(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tpl := &Template{ProjectID: "proj-1", ID: "tpl-1", Name: "nbpipe", Version: 1,
		YAML: "apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: nbpipe\nspec:\n  steps:\n    - name: train\n      run:\n        path: train.ipynb\n        command: [sh, -c, 'papermill \"$PIPER_SCRIPT_PATH\" out.ipynb']\n"}
	var runVersion, sweepVersion, gotExperiment string
	var gotTrials []SweepTrial
	var runName string
	handler := NewHandler(HandlerDeps{
		Templates: &stubTemplateRepo{templates: map[string]*Template{"tpl-1": tpl}},
		StartRun: func(_ context.Context, templateVersionID string, req RunRequest) (string, error) {
			runVersion, runName = templateVersionID, req.Name
			return "r0", nil
		},
		StartSweep: func(_ context.Context, templateVersionID string, req SweepRequest) ([]string, error) {
			sweepVersion, gotExperiment, gotTrials = templateVersionID, req.Experiment, req.Runs
			return []string{"r1", "r2"}, nil
		},
	})
	router := gin.New()
	handler.RegisterRoutes(project.NewRoleRoutes(router.Group("/projects/:project_id", func(c *gin.Context) {
		ctx := project.WithContext(c.Request.Context(), project.Context{ID: "proj-1", Role: security.ProjectRoleMember})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/projects/proj-1/pipeline-templates/tpl-1/run", strings.NewReader(`{"name":"first"}`)))
	if rec.Code != http.StatusCreated || runVersion != "tpl-1" || runName != "first" || rec.Body.String() != `{"run_id":"r0"}` {
		t.Fatalf("run: status = %d, version = %q, body = %s", rec.Code, runVersion, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/projects/proj-1/pipeline-templates/tpl-1/sweep",
		strings.NewReader(`{"experiment":" lr ","runs":[{"params":{"lr":0.1}},{"name":"low","params":{"lr":0.01}}]}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated || rec.Body.String() != `{"experiment":"lr","run_ids":["r1","r2"]}` {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if sweepVersion != "tpl-1" || gotExperiment != "lr" || len(gotTrials) != 2 || gotTrials[1].Params["lr"] != 0.01 || gotTrials[1].Name != "low" {
		t.Fatalf("version = %q, experiment = %q, trials = %v", sweepVersion, gotExperiment, gotTrials)
	}

	for _, body := range []string{`{"experiment":"","runs":[{}]}`, `{"experiment":"x","runs":[]}`,
		`{"experiment":"x","runs":[{}` + strings.Repeat(",{}", MaxSweepRuns) + `]}`} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/projects/proj-1/pipeline-templates/tpl-1/sweep", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400", body, rec.Code)
		}
	}
}

type failingWorkspace struct{ notebook.WorkspaceReader }

func (failingWorkspace) Stat(context.Context, *notebook.NotebookVolume, string) (bool, int64, error) {
	return false, 0, errors.New("workspace unavailable")
}

// The template row is the commit point of a submit: a failure before it
// (here the snapshot upload, or an explicit version that exists) leaves no
// row and starts no write after it.
func TestSubmitFailureLeavesNoRow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	existing := &Template{ProjectID: "proj-a", ID: "tpl-1", Name: "train", Version: 3}
	repo := &stubTemplateRepo{templates: map[string]*Template{"tpl-1": existing}}
	handler := NewHandler(HandlerDeps{Service: NewService(ServiceDeps{
		Templates: repo,
		Volumes:   oneVolumeRepo{vol: &notebook.NotebookVolume{ID: "vol-a", ProjectID: "proj-a"}},
		Workspace: failingWorkspace{},
		Store:     storage.NewMemStore(),
		Parse:     pipeline.Parse, ValidatePipeline: acceptPipeline,
	})})
	router := gin.New()
	handler.RegisterRoutes(project.NewRoleRoutes(router.Group("/projects/:project_id", func(c *gin.Context) {
		ctx := project.WithContext(c.Request.Context(), project.Context{ID: "proj-a", Role: security.ProjectRoleAdmin})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})))
	submit := func(yaml string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"yaml": yaml, "volume_id": "vol-a"})
		req := httptest.NewRequest(http.MethodPost, "/projects/proj-a/pipeline-templates", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	local := "apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: train\n%sspec:\n  steps:\n    - name: s\n      run:\n        source: local\n        path: main.py\n        command: [python3, main.py]\n"

	if rec := submit(fmt.Sprintf(local, "")); rec.Code != http.StatusInternalServerError {
		t.Fatalf("snapshot failure: status = %d, body = %s; want 500", rec.Code, rec.Body.String())
	}
	if rec := submit(fmt.Sprintf(local, "  version: 3\n")); rec.Code != http.StatusConflict {
		t.Fatalf("existing version: status = %d, body = %s; want 409", rec.Code, rec.Body.String())
	}
	if len(repo.created) != 0 {
		t.Fatalf("failed submits created rows: %+v", repo.created)
	}
}

// A path may be written with "./"; the snapshot holds the file under its plain name.
func TestSnapshotKeysArePlainNames(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{"train.py": "t", "lib/a.py": "a"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(ServiceDeps{Workspace: notebook.LocalWorkspaceReader{}, Store: store})
	vol := &notebook.NotebookVolume{WorkDir: dir}
	for version, paths := range map[string][]string{"v1": {"./train.py", "./lib/"}, "v2": {"."}} {
		if err := svc.uploadSnapshot(context.Background(), "p", version, vol, paths); err != nil {
			t.Fatalf("%v: %v", paths, err)
		}
		prefix := objectkey.Snapshot("p", version)
		objs, err := store.List(context.Background(), prefix, "")
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, o := range objs {
			names = append(names, strings.TrimPrefix(o.Key, prefix))
		}
		if got := strings.Join(names, ","); got != "lib/a.py,train.py" {
			t.Errorf("%v stored %s", paths, got)
		}
	}
}
