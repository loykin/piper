package runlifecycle

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/queue"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/template"
)

// localSourceYAML has one step that reads the run's template snapshot.
const localSourceYAML = `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: nb
  version: 1
spec:
  steps:
    - name: train
      run:
        path: train.py
        command: ["python3", "$PIPER_SCRIPT_PATH"]
`

// capturingBackend records every dispatched task.
type capturingBackend struct{ tasks chan *proto.Task }

func (b *capturingBackend) Dispatch(task *proto.Task) error {
	b.tasks <- task
	return nil
}

func (b *capturingBackend) Resume(*proto.Task) {}

func (b *capturingBackend) CancelRun(context.Context, string) error { return nil }

func (b *capturingBackend) next(t *testing.T) *proto.Task {
	t.Helper()
	select {
	case task := <-b.tasks:
		return task
	case <-time.After(3 * time.Second):
		t.Fatal("no task dispatched")
		return nil
	}
}

type templateSourceFixture struct {
	ctx     context.Context
	repos   *execstore.Repos
	m       *Manager
	backend *capturingBackend
	version *template.Template
}

func newTemplateSourceFixture(t *testing.T) *templateSourceFixture {
	t.Helper()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	ctx := project.WithContext(context.Background(), project.Context{ID: "project-a"})
	if err := repos.Project.Create(ctx, "project-a"); err != nil {
		t.Fatalf("Project.Create: %v", err)
	}
	creds, err := credential.NewStore(repos.Credential, "pbkdf2:test", nil)
	if err != nil {
		t.Fatalf("credential.NewStore: %v", err)
	}
	q := queue.NewQueue(context.Background(), repos.Run, repos.Step)
	t.Cleanup(func() { _ = q.Close(context.Background()) })
	backend := &capturingBackend{tasks: make(chan *proto.Task, 16)}
	q.SetBackend(backend)

	version := &template.Template{ProjectID: "project-a", Name: "nb", Version: 1, YAML: localSourceYAML, SnapshotID: "snap-1", Tags: []string{}}
	if err := repos.PipelineTemplate.Create(ctx, version); err != nil {
		t.Fatalf("PipelineTemplate.Create: %v", err)
	}
	m := New(Deps{
		ValidatePipeline: acceptPipeline,
		RunRepo:          repos.Run,
		StepRepo:         repos.Step,
		ScheduleRepo:     repos.Schedule,
		ProjectRepo:      repos.Project,
		TemplateVersions: repos.PipelineTemplate.Get,
		Queue:            q,
		Credentials:      creds,
		OutputDir:        t.TempDir(),
	})
	return &templateSourceFixture{ctx: ctx, repos: repos, m: m, backend: backend, version: version}
}

// A run started from a template version records the version, keeps its YAML
// verbatim, and its task carries the version's snapshot key (the agent
// fetches it for source: local steps).
func TestTemplateRunRecordsVersionAndSnapshot(t *testing.T) {
	f := newTemplateSourceFixture(t)
	runID, err := f.m.StartRunFromAPI(f.ctx, RunRequest{TemplateVersionID: f.version.ID})
	if err != nil {
		t.Fatalf("StartRunFromAPI: %v", err)
	}
	r, err := f.repos.Run.Get(f.ctx, "project-a", runID)
	if err != nil || r == nil {
		t.Fatalf("Run.Get: %v, %v", r, err)
	}
	if r.TemplateVersionID != f.version.ID || r.PipelineYAML != localSourceYAML {
		t.Fatalf("run = version %q yaml %q", r.TemplateVersionID, r.PipelineYAML)
	}
	if got := f.backend.next(t).SourceSnapshot; got != objectkey.Snapshot("project-a", "snap-1") {
		t.Fatalf("task SourceSnapshot = %q", got)
	}
}

// A raw-YAML run has no snapshot, so source: local with a path is the
// caller's error and no run is created.
func TestRawRunWithLocalSourceIsRejected(t *testing.T) {
	f := newTemplateSourceFixture(t)
	_, err := f.m.StartRunFromAPI(f.ctx, RunRequest{YAML: localSourceYAML})
	if !errors.Is(err, pipeline.ErrInvalidRunInput) || err.Error() != "run uses source: local; run it from a pipeline template version" {
		t.Fatalf("err = %v", err)
	}
	runs, err := f.repos.Run.List(f.ctx, "project-a", run.RunFilter{})
	if err != nil || len(runs) != 0 {
		t.Fatalf("runs = %v, %v; want none", runs, err)
	}
}

// Runs keep their YAML, but Rerun re-derives the snapshot from the version:
// once it is deleted it fails with a named error.
func TestRerunAfterVersionDeleteFailsWithNamedError(t *testing.T) {
	f := newTemplateSourceFixture(t)
	runID, err := f.m.StartRunFromAPI(f.ctx, RunRequest{TemplateVersionID: f.version.ID})
	if err != nil {
		t.Fatalf("StartRunFromAPI: %v", err)
	}
	f.backend.next(t)
	if err := f.repos.PipelineTemplate.Delete(f.ctx, "project-a", f.version.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	_, err = f.m.RerunRun(f.ctx, "project-a", runID, "")
	want := "template version " + f.version.ID + " no longer exists"
	if !errors.Is(err, pipeline.ErrInvalidRunInput) || err.Error() != want {
		t.Fatalf("RerunRun err = %v, want %q", err, want)
	}
}

// Recovery re-derives the snapshot from the run's template_version_id, and
// fails the run when the version is gone.
func TestRecoveryRederivesSourceSnapshot(t *testing.T) {
	f := newTemplateSourceFixture(t)
	now := time.Now().UTC()
	for id, versionID := range map[string]string{"run-kept": f.version.ID, "run-orphan": "deleted-version"} {
		if err := f.repos.Run.Create(f.ctx, &run.Run{
			ID: id, ProjectID: "project-a", PipelineName: "nb", Status: run.StatusRunning,
			StartedAt: now, PipelineYAML: localSourceYAML, ParamsJSON: "{}", TemplateVersionID: versionID,
		}); err != nil {
			t.Fatalf("Run.Create: %v", err)
		}
	}

	f.m.RecoverInterruptedRuns(context.Background())

	task := f.backend.next(t)
	if task.RunID != "run-kept" || task.SourceSnapshot != objectkey.Snapshot("project-a", "snap-1") {
		t.Fatalf("recovered task = run %q snapshot %q", task.RunID, task.SourceSnapshot)
	}
	got, err := f.repos.Run.Get(f.ctx, "project-a", "run-orphan")
	if err != nil || got == nil || got.Status != run.StatusFailed {
		t.Fatalf("run with a deleted version = %+v, %v; want failed", got, err)
	}
}

// A schedule deployed from a version fires runs of that version.
func TestBackfillOfTemplateScheduleStartsVersionRuns(t *testing.T) {
	f := newTemplateSourceFixture(t)
	now := time.Now().UTC()
	if err := f.repos.Schedule.Create(f.ctx, &schedule.Schedule{
		ID: "sch-1", ProjectID: "project-a", Name: "nb", VersionID: f.version.ID,
		ScheduleType: "cron", CronExpr: "0 * * * *", ParamsJSON: "{}", Enabled: true,
		NextRunAt: now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("Schedule.Create: %v", err)
	}
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	runIDs, err := f.m.BackfillSchedule(f.ctx, "project-a", "sch-1", from, from, "")
	if err != nil || len(runIDs) != 1 {
		t.Fatalf("BackfillSchedule = %v, %v", runIDs, err)
	}
	r, _ := f.repos.Run.Get(f.ctx, "project-a", runIDs[0])
	if r == nil || r.TemplateVersionID != f.version.ID || r.ScheduleID != "sch-1" {
		t.Fatalf("backfilled run = %+v", r)
	}
	if got := f.backend.next(t).SourceSnapshot; got != objectkey.Snapshot("project-a", "snap-1") {
		t.Fatalf("task SourceSnapshot = %q", got)
	}
}
