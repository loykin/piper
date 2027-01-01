//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/integration/mlflow"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/controlstore"
	controlpostgres "github.com/loykin/piper/internal/store/controlstore/postgres"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/store/repotest"
	"github.com/loykin/piper/internal/store/storetest"
	"github.com/loykin/piper/internal/tensorboard"
)

// openPostgresRepos returns the execution plane of openPostgresPlanes.
func openPostgresRepos(t *testing.T) *execstore.Repos {
	t.Helper()
	_, repos := openPostgresPlanes(t)
	return repos
}

// openPostgresPlanes opens both planes on one Postgres database, as a
// bundled process with one shared DSN does: the table sets are disjoint and
// each migration set has its own version table.
func openPostgresPlanes(t *testing.T) (*controlstore.Repos, *execstore.Repos) {
	t.Helper()
	dsn := newDatabase(t)
	control, err := controlstore.Open(store.DBConfig{Driver: "postgres", DSN: dsn})
	if err != nil {
		t.Fatalf("open control store: %v", err)
	}
	t.Cleanup(func() { _ = control.Close() })
	repos, err := execstore.Open(store.DBConfig{Driver: "postgres", DSN: dsn})
	if err != nil {
		t.Fatalf("open execution store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	return control, repos
}

func TestRunRepo_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)

	const projectID = "run-repo"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.RunRepoSuite(t, repos.Run, repos.Step, projectID)
}

func TestPipelineTemplateRepo_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)

	const projectID = "template-repo"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.TemplateRepoSuite(t, repos.PipelineTemplate, projectID)
}

func TestDirectoryRepo_Postgres(t *testing.T) {
	control, _ := openPostgresPlanes(t)
	repotest.DirectoryRepoSuite(t, control.Directory)
}

func TestExecutionProjectRepo_Postgres(t *testing.T) {
	repos := openPostgresRepos(t)
	repotest.ExecutionProjectRepoSuite(t, repos.Project)
}

func TestFederationRepo_Postgres(t *testing.T) {
	control, _ := openPostgresPlanes(t)
	repotest.FederationRepoSuite(t, control.Federation, control.Directory)
}

func TestAgentTokenRepo_Postgres(t *testing.T) {
	control, _ := openPostgresPlanes(t)
	exec := control.Executor()
	repotest.AgentTokenRepoSuite(t, control.Directory,
		controlpostgres.NewUserRepo(exec, store.PrimarySource),
		controlpostgres.NewMemberRepo(exec, store.PrimarySource),
		controlpostgres.NewAgentTokenRepo(exec, store.PrimarySource))
}

func TestUserAndSessionRepos_Postgres(t *testing.T) {
	control, _ := openPostgresPlanes(t)
	exec := control.Executor()
	repotest.UserRepoSuite(t, controlpostgres.NewUserRepo(exec, store.PrimarySource))
	repotest.SessionRepoSuite(t, controlpostgres.NewUserRepo(exec, store.PrimarySource), controlpostgres.NewSessionRepo(exec, store.PrimarySource))
}

func TestProjectMutationRepo_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)
	const projectID = "project-mutation-repo"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.ProjectMutationRepoSuite(t, repos.ProjectMutation, projectID)
}

func TestStepRepo_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)

	const projectID = "step-repo"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.StepRepoSuite(t, repos.Step, projectID)
}

func TestCredentialRepo_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)

	const projectID = "secret-repo"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.CredentialRepoSuite(t, repos.Credential, projectID)
}

func TestMlflowRepo_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)

	const projectID = "mlflow-repo"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.MLflowRepoSuite(t, repos.Mlflow, projectID)
}

func TestOutboxRepo_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)

	const projectID = "outbox-repo"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.OutboxRepoSuite(t, repos.Outbox, repos.Mlflow, projectID)
}

func TestNotebookExecutionRepo_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)

	const projectID = "notebook-execution-repo"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.NotebookExecutionRepoSuite(t, repos.NotebookExecution, projectID)
}

func TestRunRequestRepo_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)

	const projectID = "run-request-repo"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.RunRequestRepoSuite(t, repos.RunRequest, projectID)
}

func TestExperimentChartRepo_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)

	const projectID = "experiment-chart-repo"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.ExperimentChartRepoSuite(t, repos.ExperimentChart, projectID)
}

// A project whose MLflow integration has outbox events must still be
// deletable: migration 00048 makes the outbox FK cascade. Run against real
// Postgres because the migration relies on the implicit constraint name.
func TestLists_Postgres(t *testing.T) {
	repos := openPostgresRepos(t)
	repotest.ListSuite(t, repos)
	repotest.ListRowSuite(t, repos)
}

func TestNotebookRepoRuns_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)

	const projectID = "notebook-run"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.NotebookRunSuite(t, repos.Notebook, projectID)
}

func TestNotebookRepoRuntime_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)

	const projectID = "notebook-runtime"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.NotebookRuntimeSuite(t, repos.Notebook, projectID)
}

func TestNotebookRepoStatusReport_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)

	const projectID = "notebook-report"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.NotebookStatusReportSuite(t, repos.Notebook, projectID)
}

func TestNotebookVolumeRepoColumns_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)

	const projectID = "notebook-volume"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.NotebookVolumeColumnsSuite(t, repos.NotebookVolume, projectID)
}

func TestServingRepoRuntime_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)

	const projectID = "serving-runtime"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.ServingRuntimeSuite(t, repos.Serving, projectID)
}

func TestProjectDeleteWithOutboxEvents_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)

	const projectID = "doomed"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	integration := &mlflow.MLflowIntegration{
		ID: "int-1", ProjectID: projectID, Name: "default",
		TrackingURI: "https://mlflow.example.com", CredentialRef: "mlflow-cred",
		Enabled: true, Default: true, ExportPipelines: true,
		ExperimentTemplate: mlflow.DefaultExperimentTemplate, ArtifactMode: string(mlflow.ArtifactModeReference),
	}
	if err := repos.Mlflow.CreateIntegration(ctx, integration); err != nil {
		t.Fatalf("CreateIntegration: %v", err)
	}
	if err := mlflow.EnqueuePipelineRunCreated(ctx, repos.Mlflow, repos.Outbox, projectID, "run-1",
		nil, "train", 1, "", "alice", "baremetal", "/api/projects/"+projectID+"/runs/run-1", time.Now()); err != nil {
		t.Fatalf("EnqueuePipelineRunCreated: %v", err)
	}
	if err := repos.Project.Delete(ctx, projectID); err != nil {
		t.Fatalf("project delete blocked by outbox events: %v", err)
	}
}

func TestScheduleRepo_Postgres(t *testing.T) {
	repos := openPostgresRepos(t)
	repotest.ScheduleRepoSuite(t, repos.Project, repos.Schedule)
}

func TestAlertRuleRepo_Postgres(t *testing.T) {
	repos := openPostgresRepos(t)
	repotest.AlertRuleRepoSuite(t, repos.Project, repos.AlertRule)
}

func TestTemplateReferences_Postgres(t *testing.T) {
	repos := openPostgresRepos(t)
	repotest.TemplateReferenceSuite(t, repos.Project, repos.PipelineTemplate, repos.Schedule, repos.Run)
}

func TestProjectScope_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)
	projectID := "notebook-scope-" + uuid.NewString()[:8]
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.ProjectDeleteSuite(t, repotest.ProjectDeleteRepos{
		Projects: repos.Project, Runs: repos.Run, Steps: repos.Step, Schedules: repos.Schedule, Services: repos.Serving, TensorBoards: repos.TensorBoard,
		Notebooks: repos.Notebook, Volumes: repos.NotebookVolume, Templates: repos.PipelineTemplate,
	})
}

func TestProjectCreatedAt_Postgres(t *testing.T) {
	repos := openPostgresRepos(t)
	repotest.ProjectCreatedAtSuite(t, repos.Project)
}

func TestTensorBoardRepo_Postgres(t *testing.T) {
	repos := openPostgresRepos(t)
	repotest.TensorBoardRepoSuite(t, repos.Project, repos.Run, repos.TensorBoard)
}

// Whoever is first wins, and never both: a run in use is whole, and a marked one
// is used by nobody. Only here do they run at the same time.
func TestMarkAndUseAtTheSameTime_Postgres(t *testing.T) {
	repos := openPostgresRepos(t)
	ctx := context.Background()
	if err := repos.Project.Create(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	ended := time.Now().UTC().Add(-time.Hour)
	used, marked := 0, 0
	for i := range 60 {
		id := fmt.Sprintf("r%d", i)
		if err := repos.Run.Create(ctx, &run.Run{ID: id, ProjectID: "p", PipelineName: "x", Status: run.StatusRunning, StartedAt: ended}); err != nil {
			t.Fatal(err)
		}
		if _, err := repos.Run.FinalizeStatusCAS(ctx, "p", id, run.StatusFailed, &ended); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var uses [3]error
		var reopened bool
		start := make(chan struct{})
		do := func(f func()) {
			wg.Add(1)
			// The one statement of a use is faster than the two of a mark.
			wait := time.Duration(rand.IntN(3000)) * time.Microsecond
			go func() { defer wg.Done(); <-start; time.Sleep(wait); f() }()
		}
		do(func() {
			uses[0] = repos.Serving.Upsert(ctx, &serving.Service{ProjectID: "p", Name: "s" + id, RunID: id, Status: serving.StatusStopped})
		})
		do(func() {
			uses[1] = repos.TensorBoard.Create(ctx, &tensorboard.TensorBoard{ProjectID: "p", Name: "t" + id, RunID: id, Status: tensorboard.StatusStopped})
		})
		if i%2 == 0 {
			do(func() { reopened, uses[2] = repos.Run.ReopenFailed(ctx, "p", id) })
		}
		for range 2 {
			do(func() {
				if _, err := repos.MarkDue(ctx, "p", run.Due{Runs: time.Now()}, 10); err != nil {
					t.Error(err)
				}
			})
		}
		close(start)
		wg.Wait()
		r, err := repos.Run.Get(ctx, "p", id)
		if err != nil {
			t.Fatal(err)
		}
		inUse := uses[0] == nil || uses[1] == nil || reopened
		if inUse == (r.Deletion != "") {
			t.Fatalf("%s: uses %v, reopened %v, deletion %q", id, uses, reopened, r.Deletion)
		}
		for _, err := range uses {
			if err != nil && !errors.Is(err, run.ErrDeleted) {
				t.Fatal(err)
			}
		}
		if inUse {
			used++
		} else {
			marked++
		}
	}
	if used == 0 || marked == 0 {
		t.Errorf("used %d, marked %d: they never met", used, marked)
	}
	t.Logf("used %d, marked %d", used, marked)
}

func TestDeletion_Postgres(t *testing.T) { storetest.Deletion(t, openPostgresRepos(t)) }

func TestDeletionOfManyMetrics_Postgres(t *testing.T) {
	storetest.DeletionOfManyMetrics(t, openPostgresRepos(t))
}

func TestMetrics_Postgres(t *testing.T) { storetest.Metrics(t, openPostgresRepos(t)) }

func TestRecords_Postgres(t *testing.T) {
	control, repos := openPostgresPlanes(t)
	storetest.Records(t, repos, control)
}
