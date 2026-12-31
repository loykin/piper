package runlifecycle

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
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

	// Names nothing can have start nothing, the good trials before them included.
	for _, refused := range []SweepRequest{
		{TemplateVersionID: "version-1", Experiment: "..", Trials: sweepTrials},
		{TemplateVersionID: "version-1", Trials: append(sweepTrials[:1:1], Trial{Name: strings.Repeat("a", run.MaxNameLength+1)})},
	} {
		if ids, err := m.StartSweep(ctx, "project-a", refused); !errors.Is(err, pipeline.ErrInvalidRunInput) || len(ids) != 0 {
			t.Fatalf("StartSweep = %v, %v; want the name refused", ids, err)
		}
	}

	_, err = m.StartSweep(ctx, "project-a", SweepRequest{
		TemplateVersionID: "version-1",
		Trials:            sweepTrials,
	})
	if err == nil {
		t.Fatal("StartSweep: expected error from failing trial")
	}

	runs, err := repos.Run.List(ctx, "project-a", run.RunFilter{})
	if err != nil {
		t.Fatalf("Run.List: %v", err)
	}
	if len(runs.Items) != 2 {
		t.Fatalf("expected 2 started trials, got %d", len(runs.Items))
	}
	if names := []string{runs.Items[0].Name, runs.Items[1].Name}; !slices.Contains(names, "low") || !slices.Contains(names, "") {
		t.Fatalf("trial names = %q, want one low and one without", names)
	}
	for _, r := range runs.Items {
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

// One bad trial among good ones starts nothing, and every problem is named.
// The same rule holds for one run.
func TestDeclaredParametersAreCheckedBeforeAnyRun(t *testing.T) {
	ctx := context.Background()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	if err := repos.Project.Create(ctx, "project-a"); err != nil {
		t.Fatalf("Project.Create: %v", err)
	}
	yaml := strings.Replace(sweepYAML, "  steps:", "  parameters: {lr: {type: number, max: 1}}\n  steps:", 1)
	m := New(Deps{
		ValidatePipeline: acceptPipeline,
		RunRepo:          repos.Run,
		TemplateVersions: func(context.Context, string, string) (*template.Template, error) {
			return &template.Template{ID: "version-1", YAML: yaml}, nil
		},
	})
	_, err = m.StartSweep(ctx, "project-a", SweepRequest{TemplateVersionID: "version-1", Trials: []Trial{
		{Params: map[string]any{"lr": 0.5}}, {Params: map[string]any{"lr": 2.0, "Lr": 1.0}}, {Params: map[string]any{"lr": "x"}},
	}})
	want := `parameters: run 2: Lr is not a parameter of this pipeline; run 2: lr must be at most 1, got 2; run 3: lr must be of type number, got "x"`
	if !errors.Is(err, pipeline.ErrInvalidRunInput) || err.Error() != want {
		t.Errorf("StartSweep = %v, want %s", err, want)
	}
	_, err = m.StartRunFromAPI(project.WithContext(ctx, project.Context{ID: "project-a"}), RunRequest{TemplateVersionID: "version-1", Params: map[string]any{"lr": 2.0}})
	if !errors.Is(err, pipeline.ErrInvalidRunInput) || !strings.Contains(err.Error(), "lr must be at most 1") {
		t.Errorf("StartRunFromAPI = %v, want a refusal", err)
	}
	if runs, err := repos.Run.List(ctx, "project-a", run.RunFilter{}); err != nil || len(runs.Items) != 0 {
		t.Errorf("runs = %d, %v; want none", len(runs.Items), err)
	}
}
