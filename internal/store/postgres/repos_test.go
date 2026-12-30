//go:build integration

package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/integration/mlflow"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/controlstore"
	controlpostgres "github.com/loykin/piper/internal/store/controlstore/postgres"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/store/repotest"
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
func TestNotebookRepoRuns_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)

	const projectID = "notebook-run"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.NotebookRunSuite(t, repos.Notebook, projectID)
}

func TestHistoryFilter_Postgres(t *testing.T) {
	ctx := context.Background()
	repos := openPostgresRepos(t)

	const projectID = "history-filter"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	repotest.HistoryFilterSuite(t, repos.Notebook, repos.Serving, projectID)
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
	repotest.TensorBoardRepoSuite(t, repos.Project, repos.TensorBoard)
}
