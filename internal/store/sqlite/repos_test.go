package sqlite_test

import (
	"context"
	"testing"

	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/store/repotest"
)

func TestRunRepo_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	const projectID = "run-repo"
	if err := repos.Project.Create(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
	repotest.RunRepoSuite(t, repos.Run, repos.Step, projectID)
}

func TestPipelineTemplateRepo_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	const projectID = "template-repo"
	if err := repos.Project.Create(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
	repotest.TemplateRepoSuite(t, repos.PipelineTemplate, projectID)
}

func TestExecutionProjectRepo_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	repotest.ExecutionProjectRepoSuite(t, repos.Project)
}

func TestProjectMutationRepo_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	const projectID = "project-mutation-repo"
	if err := repos.Project.Create(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
	repotest.ProjectMutationRepoSuite(t, repos.ProjectMutation, projectID)
}

func TestStepRepo_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	const projectID = "step-repo"
	if err := repos.Project.Create(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
	repotest.StepRepoSuite(t, repos.Step, projectID)
}

func TestCredentialRepo_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	const projectID = "secret-repo"
	if err := repos.Project.Create(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
	repotest.CredentialRepoSuite(t, repos.Credential, projectID)
}

func TestMlflowRepo_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	const projectID = "mlflow-repo"
	if err := repos.Project.Create(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
	repotest.MLflowRepoSuite(t, repos.Mlflow, projectID)
}

func TestOutboxRepo_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	const projectID = "outbox-repo"
	if err := repos.Project.Create(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
	repotest.OutboxRepoSuite(t, repos.Outbox, repos.Mlflow, projectID)
}

func TestNotebookExecutionRepo_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	const projectID = "notebook-execution-repo"
	if err := repos.Project.Create(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
	repotest.NotebookExecutionRepoSuite(t, repos.NotebookExecution, projectID)
}

func TestRunRequestRepo_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	const projectID = "run-request-repo"
	if err := repos.Project.Create(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
	repotest.RunRequestRepoSuite(t, repos.RunRequest, projectID)
}

func TestExperimentChartRepo_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	const projectID = "experiment-chart-repo"
	if err := repos.Project.Create(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
	repotest.ExperimentChartRepoSuite(t, repos.ExperimentChart, projectID)
}

func TestScheduleRepo_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	repotest.ScheduleRepoSuite(t, repos.Project, repos.Schedule)
}

func TestAlertRuleRepo_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	repotest.AlertRuleRepoSuite(t, repos.Project, repos.AlertRule)
}

func TestTemplateReferences_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	repotest.TemplateReferenceSuite(t, repos.Project, repos.PipelineTemplate, repos.Schedule, repos.Run)
}

func TestProjectScope_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	projectID := "notebook-scope"
	if err := repos.Project.Create(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
	repotest.ProjectDeleteSuite(t, repotest.ProjectDeleteRepos{
		Projects: repos.Project, Runs: repos.Run, Steps: repos.Step, Schedules: repos.Schedule, Services: repos.Serving, TensorBoards: repos.TensorBoard,
		Notebooks: repos.Notebook, Volumes: repos.NotebookVolume, Templates: repos.PipelineTemplate,
	})
}

func TestProjectCreatedAt_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	repotest.ProjectCreatedAtSuite(t, repos.Project)
}

func TestTensorBoardRepo_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	repotest.TensorBoardRepoSuite(t, repos.Project, repos.Run, repos.TensorBoard)
}

func TestLists_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	repotest.ListSuite(t, repos)
	repotest.ListRowSuite(t, repos)
}
