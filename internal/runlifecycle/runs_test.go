package runlifecycle

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/queue"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/template"
)

const sweepYAML = `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: sweep
spec:
  steps:
    - name: train
      run:
        command: ["echo", "hi"]
`

// failNthCreateRunRepo fails the n-th Create call (1-based) and delegates
// everything else to the real repository.
type failNthCreateRunRepo struct {
	run.Repository
	n     int
	calls int
}

func (r *failNthCreateRunRepo) Create(ctx context.Context, rr *run.Run) error {
	r.calls++
	if r.calls == r.n {
		return errors.New("create failed")
	}
	return r.Repository.Create(ctx, rr)
}

// TestStartSweepCancelsStartedTrialsThroughQueue: when a later trial fails to
// start, the trials already started are canceled in the queue (no longer
// tracked, steps canceled) and their run rows end canceled.
func TestStartSweepCancelsStartedTrialsThroughQueue(t *testing.T) {
	ctx := context.Background()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	if err := repos.Project.Create(ctx, "project-a"); err != nil {
		t.Fatalf("Project.Create: %v", err)
	}
	creds, err := credential.NewStore(repos.Credential, "pbkdf2:test", nil)
	if err != nil {
		t.Fatalf("credential.NewStore: %v", err)
	}
	q := queue.NewQueue(ctx, repos.Run, repos.Step)
	t.Cleanup(func() { _ = q.Close(context.Background()) })

	runRepo := &failNthCreateRunRepo{Repository: repos.Run, n: 3}
	m := New(Deps{
		ValidatePipeline: acceptPipeline,
		RunRepo:          runRepo,
		StepRepo:         repos.Step,
		Queue:            q,
		Credentials:      creds,
		OutputDir:        t.TempDir(),
		TemplateVersions: func(context.Context, string, string) (*template.Template, error) {
			return &template.Template{ID: "version-1", YAML: sweepYAML}, nil
		},
	})

	_, err = m.StartSweep(ctx, "project-a", SweepRequest{
		TemplateVersionID: "version-1",
		Trials:            []map[string]any{{"lr": 1}, {"lr": 2}, {"lr": 3}},
	})
	if err == nil {
		t.Fatal("StartSweep: expected error from failing trial")
	}

	runs, err := repos.Run.List(ctx, "project-a", run.RunFilter{})
	if err != nil {
		t.Fatalf("Run.List: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("expected 2 started trials, got %d", len(runs))
	}
	for _, r := range runs {
		if q.IsTracking(r.ID) {
			t.Fatalf("run %s still tracked by the queue", r.ID)
		}
		deadline := time.Now().Add(2 * time.Second)
		for {
			got, err := repos.Run.Get(ctx, "project-a", r.ID)
			if err == nil && got != nil && got.Status == run.StatusCanceled {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("run %s did not end canceled: %+v err=%v", r.ID, got, err)
			}
			time.Sleep(10 * time.Millisecond)
		}
		steps, err := repos.Step.List(ctx, "project-a", r.ID)
		if err != nil {
			t.Fatalf("Step.List: %v", err)
		}
		for _, s := range steps {
			if s.Status != "canceled" {
				t.Fatalf("run %s step %s status = %q, want canceled", r.ID, s.StepName, s.Status)
			}
		}
	}
}

func acceptPipeline(*pipeline.Pipeline) error { return nil }

// lateRunRepo hides the first Get, so the caller goes on to Create a run
// that another attempt has created meanwhile.
type lateRunRepo struct {
	run.Repository
	hidden bool
}

func (r *lateRunRepo) Get(ctx context.Context, projectID, id string) (*run.Run, error) {
	if !r.hidden {
		r.hidden = true
		return nil, nil
	}
	return r.Repository.Get(ctx, projectID, id)
}

// TestSubmitRunRaceStartsOneRun: two attempts of one operation both see no
// run and both create it. The primary key lets one through; the other
// answers with the same run and dispatches nothing.
func TestSubmitRunRaceStartsOneRun(t *testing.T) {
	f := newTemplateSourceFixture(t)
	req := RunRequest{YAML: sweepYAML}
	first, err := f.m.SubmitRun(f.ctx, "operation-1", req)
	if err != nil || first != "operation-1" {
		t.Fatalf("SubmitRun = %q, %v; want operation-1", first, err)
	}
	f.backend.next(t)

	f.m.deps.RunRepo = &lateRunRepo{Repository: f.repos.Run}
	second, err := f.m.SubmitRun(f.ctx, "operation-1", req)
	if err != nil || second != first {
		t.Fatalf("the losing attempt = %q, %v; want %q", second, err, first)
	}
	runs, err := f.repos.Run.List(f.ctx, "project-a", run.RunFilter{})
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v, %v; want one", runs, err)
	}
	select {
	case task := <-f.backend.tasks:
		t.Fatalf("the losing attempt dispatched %+v", task)
	case <-time.After(200 * time.Millisecond):
	}

	fresh, err := f.m.SubmitRun(f.ctx, "", req)
	if err != nil || fresh == "" || fresh == first {
		t.Fatalf("SubmitRun without an operation = %q, %v; want a new run id", fresh, err)
	}
}

// TestSubmitRunAnswersWithTheExistingRun: the operation's run answers even
// when the request would no longer be accepted; nothing is validated again.
func TestSubmitRunAnswersWithTheExistingRun(t *testing.T) {
	f := newTemplateSourceFixture(t)
	req := RunRequest{YAML: sweepYAML}
	if _, err := f.m.SubmitRun(f.ctx, "operation-1", req); err != nil {
		t.Fatal(err)
	}
	f.m.deps.ValidatePipeline = func(*pipeline.Pipeline) error { return errors.New("no longer accepted") }
	if again, err := f.m.SubmitRun(f.ctx, "operation-1", req); err != nil || again != "operation-1" {
		t.Fatalf("SubmitRun of an existing run = %q, %v; want operation-1", again, err)
	}
}
