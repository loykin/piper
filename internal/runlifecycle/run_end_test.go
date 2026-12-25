package runlifecycle

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/event"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/queue"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/template"
)

// missingCredentialYAML starts only if credential "gone" resolves.
const missingCredentialYAML = `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: needs-token
spec:
  steps:
    - name: train
      run:
        command: ["echo", "hi"]
      options:
        env:
          - name: TOKEN
            valueFrom:
              credentialRef:
                name: gone
                key: token
`

const cyclicYAML = `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: cyclic
spec:
  steps:
    - name: a
      depends_on: [b]
      run:
        command: ["true"]
    - name: b
      depends_on: [a]
      run:
        command: ["true"]
`

type runEndFixture struct {
	m        *Manager
	q        *queue.Queue
	repos    *execstore.Repos
	events   <-chan event.Event
	outcomes atomic.Int64
}

func newRunEndFixture(t *testing.T) *runEndFixture {
	t.Helper()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	if err := repos.Project.Create(t.Context(), "project-a"); err != nil {
		t.Fatal(err)
	}
	creds, err := credential.NewStore(repos.Credential, "pbkdf2:test", nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &runEndFixture{repos: repos, q: queue.NewQueue(context.Background(), repos.Run, repos.Step)}
	t.Cleanup(func() { _ = f.q.Close(context.Background()) })
	hub := event.NewHub()
	events, unsubscribe := hub.Subscribe()
	t.Cleanup(unsubscribe)
	f.events = events
	f.q.SetEventPublisher(hub)
	f.q.OnRunOutcome = func(_ context.Context, projectID, _, status string, pl *pipeline.Pipeline) {
		// The callbacks read the spec (on_failure.notify), so there is always one.
		if projectID == "project-a" && status == run.StatusFailed && pl != nil {
			f.outcomes.Add(1)
		}
	}
	f.m = New(Deps{
		ValidatePipeline: acceptPipeline,
		RunRepo:          repos.Run,
		StepRepo:         repos.Step,
		ProjectRepo:      repos.Project,
		Queue:            f.q,
		Credentials:      creds,
		OutputDir:        t.TempDir(),
		TemplateVersions: func(context.Context, string, string) (*template.Template, error) {
			return nil, errors.New("version store unavailable")
		},
	})
	return f
}

// wantFailedOnce checks that run id ended failed with one run.completed
// event and one outcome, and that its step says why.
func (f *runEndFixture) wantFailedOnce(t *testing.T, id, step, cause string) {
	t.Helper()
	got, err := f.repos.Run.Get(t.Context(), "project-a", id)
	if err != nil || got == nil || got.Status != run.StatusFailed || got.EndedAt == nil {
		t.Fatalf("run = %+v, %v; want failed with an end time", got, err)
	}
	var ends []string
	for len(f.events) > 0 {
		if e := <-f.events; strings.HasPrefix(e.Type, "run.") {
			ends = append(ends, e.Type+" "+e.Fields["status"].(string)+" "+e.Fields["run_id"].(string))
		}
	}
	if len(ends) != 1 || ends[0] != "run.completed failed "+id {
		t.Fatalf("run events = %q, want one run.completed failed for %s", ends, id)
	}
	if n := f.outcomes.Load(); n != 1 {
		t.Fatalf("%d outcomes, want 1", n)
	}
	steps, err := f.repos.Step.List(t.Context(), "project-a", id)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range steps {
		if s.StepName == "finished" {
			if s.Status != run.StepDone {
				t.Fatalf("finished step became %q", s.Status)
			}
			continue
		}
		if s.StepName != step || s.Status != run.StepFailed || !strings.Contains(s.Error, cause) || s.EndedAt == nil {
			t.Fatalf("step = %+v, want %s failed with %q", s, step, cause)
		}
	}
}

func TestRunThatCannotStartEndsFailed(t *testing.T) {
	f := newRunEndFixture(t)
	pl, err := pipeline.Parse([]byte(missingCredentialYAML))
	if err != nil {
		t.Fatal(err)
	}
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		t.Fatal(err)
	}
	id, err := f.m.StartRun(t.Context(), pl, dag, StartRunOptions{ProjectID: "project-a", YAML: missingCredentialYAML})
	if err != nil {
		t.Fatalf("StartRun = %q, %v; want the failed run", id, err)
	}
	f.wantFailedOnce(t, id, "train", "gone")

	// It has ended: canceling it changes and announces nothing.
	if err := f.m.CancelRun(t.Context(), "project-a", id); err != nil {
		t.Fatal(err)
	}
	if len(f.events) != 0 {
		t.Fatalf("cancel of an ended run emitted %+v", <-f.events)
	}
}

func TestMissingNotificationCredentialIsRefused(t *testing.T) {
	f := newRunEndFixture(t)
	yamlText := strings.Replace(missingCredentialYAML, "spec:\n", "spec:\n  on_failure:\n    notify:\n      - credential_ref: gone\n", 1)
	pl, err := pipeline.Parse([]byte(yamlText))
	if err != nil {
		t.Fatal(err)
	}
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := f.m.StartRun(t.Context(), pl, dag, StartRunOptions{ProjectID: "project-a", YAML: yamlText}); id != "" || !errors.Is(err, pipeline.ErrInvalidRunInput) {
		t.Fatalf("StartRun = %q, %v; want no run and the caller's error", id, err)
	}
}

func TestRunThatCannotBeRecoveredEndsFailed(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, versionID, cause string }{
		"no yaml":            {yaml: "", cause: "no pipeline YAML"},
		"unreadable yaml":    {yaml: "spec: [", cause: "parse pipeline"},
		"cycle":              {yaml: cyclicYAML, cause: "build dag"},
		"missing credential": {yaml: missingCredentialYAML, cause: "gone"},
		"missing version":    {yaml: sweepYAML, versionID: "v1", cause: "version store unavailable"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRunEndFixture(t)
			now := time.Now().UTC()
			if err := f.repos.Run.Create(t.Context(), &run.Run{ID: "r", ProjectID: "project-a", PipelineName: "p", Status: run.StatusRunning, StartedAt: now, PipelineYAML: tc.yaml, ParamsJSON: "{}", TemplateVersionID: tc.versionID}); err != nil {
				t.Fatal(err)
			}
			for stepName, status := range map[string]string{"finished": run.StepDone, "train": run.StepRunning} {
				if err := f.repos.Step.Upsert(t.Context(), &run.Step{ProjectID: "project-a", RunID: "r", StepName: stepName, Status: status, StartedAt: &now, Attempts: 1}); err != nil {
					t.Fatal(err)
				}
			}
			f.m.RecoverInterruptedRuns(t.Context())
			f.wantFailedOnce(t, "r", "train", tc.cause)
			f.m.RecoverInterruptedRuns(t.Context())
			if len(f.events) != 0 || f.outcomes.Load() != 1 {
				t.Fatal("the run ended twice")
			}
		})
	}
}
