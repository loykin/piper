package sqlite_test

import (
	"context"
	"testing"
	"time"

	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/repotest"
	sqliterepo "github.com/loykin/piper/internal/store/sqlite"
	"github.com/loykin/piper/pkg/auth"
	"github.com/loykin/piper/pkg/schedule"
)

func TestUserRepoUsernameRoundTrip(t *testing.T) {
	repos, err := store.OpenControl(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })

	repo := sqliterepo.NewUserRepo(repos.Executor(), store.PrimarySource)
	now := time.Now().UTC()
	want := &auth.User{
		ID:           "user-1",
		Username:     "pipeline-operator",
		PasswordHash: "hash",
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := repo.Create(context.Background(), want); err != nil {
		t.Fatalf("create user: %v", err)
	}
	got, err := repo.GetByUsername(context.Background(), want.Username)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if got.ID != want.ID || got.Username != want.Username {
		t.Fatalf("user = %#v, want id=%q username=%q", got, want.ID, want.Username)
	}
}

func TestRunRepo_SQLite(t *testing.T) {
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	const projectID = "run-repo"
	if err := repos.Project.Create(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
	repotest.RunRepoSuite(t, repos.Run, projectID)
}

func TestPipelineTemplateRepo_SQLite(t *testing.T) {
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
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

func TestDirectoryRepo_SQLite(t *testing.T) {
	control, err := store.OpenControl(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = control.Close() })
	repotest.DirectoryRepoSuite(t, control.Directory)
}

func TestExecutionProjectRepo_SQLite(t *testing.T) {
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	repotest.ExecutionProjectRepoSuite(t, repos.Project)
}

func TestFederationRepo_SQLite(t *testing.T) {
	control, err := store.OpenControl(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = control.Close() })
	repotest.FederationRepoSuite(t, control.Federation, control.Directory)
}

func TestSubmissionRepo_SQLite(t *testing.T) {
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	const projectID = "submission-repo"
	if err := repos.Project.Create(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
	repotest.SubmissionRepoSuite(t, repos.Submission, projectID)
}

func TestProjectMutationRepo_SQLite(t *testing.T) {
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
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
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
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
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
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
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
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
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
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
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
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

// TestScheduleTimeRoundTrip verifies that time.Time values stored via ClaimRun
// are correctly read back by ListEnabled. A failed round-trip would cause
// LoadFromRepo to see a wrong NextRunAt after server restart.
func TestScheduleTimeRoundTrip(t *testing.T) {
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	ctx := context.Background()
	if err := repos.Project.Create(ctx, "p1"); err != nil {
		t.Fatal(err)
	}

	nextRunAt := time.Date(2026, 6, 27, 11, 0, 0, 0, time.UTC) // 20:00 KST
	sc := &schedule.Schedule{
		ProjectID: "p1", ID: "sch-rt", Name: "rt", PipelineYAML: "metadata:\n  name: rt\n",
		ScheduleType: "cron", CronExpr: "0 * * * *",
		Enabled: true, NextRunAt: nextRunAt,
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	if err := repos.Schedule.Create(ctx, sc); err != nil {
		t.Fatalf("Create: %v", err)
	}

	enabled, err := repos.Schedule.ListEnabled(ctx)
	if err != nil {
		t.Fatalf("ListEnabled: %v", err)
	}
	if len(enabled) != 1 {
		t.Fatalf("expected 1 schedule, got %d", len(enabled))
	}
	if !enabled[0].NextRunAt.Equal(nextRunAt) {
		t.Errorf("after Create: NextRunAt = %v, want %v", enabled[0].NextRunAt, nextRunAt)
	}

	// Simulate scheduleFired claiming a run and advancing next_run_at to the following hour.
	nextAfter := time.Date(2026, 6, 27, 12, 0, 0, 0, time.UTC) // 21:00 KST
	claimed, err := repos.Schedule.ClaimRun(ctx, "p1", "sch-rt", nextRunAt, time.Now().UTC(), nextAfter)
	if err != nil {
		t.Fatalf("ClaimRun: %v", err)
	}
	if !claimed {
		t.Fatal("ClaimRun: expected to claim, got false")
	}

	enabled2, err := repos.Schedule.ListEnabled(ctx)
	if err != nil {
		t.Fatalf("ListEnabled after ClaimRun: %v", err)
	}
	if len(enabled2) != 1 {
		t.Fatalf("expected 1 schedule after ClaimRun, got %d", len(enabled2))
	}
	if !enabled2[0].NextRunAt.Equal(nextAfter) {
		t.Errorf("after ClaimRun: NextRunAt = %v, want %v", enabled2[0].NextRunAt, nextAfter)
	}

	// Verify the loaded value is in the future relative to 2026-06-27T10:00Z (before 20:00 KST).
	simulatedRestartTime := time.Date(2026, 6, 27, 10, 27, 49, 0, time.UTC)
	if enabled2[0].NextRunAt.Before(simulatedRestartTime) {
		t.Errorf("NextRunAt %v should NOT be before restart time %v — misfire would be triggered incorrectly",
			enabled2[0].NextRunAt, simulatedRestartTime)
	}
}

func TestScheduleMaxRunsRoundTrip(t *testing.T) {
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	ctx := context.Background()
	if err := repos.Project.Create(ctx, "p1"); err != nil {
		t.Fatal(err)
	}

	sc := &schedule.Schedule{
		ProjectID:    "p1",
		ID:           "sch-max",
		PipelineYAML: "metadata:\n  name: x\n",
		Name:         "max",
		ScheduleType: "cron",
		CronExpr:     "0 * * * *",
		Enabled:      true,
		MaxRuns:      3,
		NextRunAt:    time.Now().UTC().Add(time.Hour),
		CreatedAt:    time.Now().UTC(),
		UpdatedAt:    time.Now().UTC(),
	}
	if err := repos.Schedule.Create(ctx, sc); err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := repos.Schedule.Get(ctx, "p1", "sch-max")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.MaxRuns != 3 {
		t.Fatalf("MaxRuns = %d, want 3", got.MaxRuns)
	}
}

func TestScheduleAtomicTransitions(t *testing.T) {
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	ctx := context.Background()
	const projectID = "schedule-atomic"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}

	createdAt := time.Date(2026, 6, 28, 0, 0, 0, 0, time.UTC)
	expectedAt := time.Date(2026, 6, 28, 1, 0, 0, 0, time.UTC)
	lastRunAt := time.Date(2026, 6, 28, 1, 0, 5, 0, time.UTC)
	nextRunAt := time.Date(2026, 6, 28, 2, 0, 0, 0, time.UTC)
	sc := &schedule.Schedule{
		ProjectID:    projectID,
		ID:           "sch-claim",
		PipelineYAML: "metadata:\n  name: x\n",
		Name:         "claim",
		ScheduleType: "cron",
		CronExpr:     "0 * * * *",
		Enabled:      true,
		NextRunAt:    expectedAt,
		CreatedAt:    createdAt,
		UpdatedAt:    createdAt,
	}
	if err := repos.Schedule.Create(ctx, sc); err != nil {
		t.Fatalf("Create: %v", err)
	}

	claimed, err := repos.Schedule.ClaimRun(ctx, projectID, sc.ID, expectedAt, lastRunAt, nextRunAt)
	if err != nil {
		t.Fatalf("ClaimRun: %v", err)
	}
	if !claimed {
		t.Fatal("ClaimRun = false, want true")
	}
	got, err := repos.Schedule.Get(ctx, projectID, sc.ID)
	if err != nil {
		t.Fatalf("Get after ClaimRun: %v", err)
	}
	if got.LastRunAt == nil || !got.LastRunAt.Equal(lastRunAt) {
		t.Fatalf("LastRunAt = %v, want %v", got.LastRunAt, lastRunAt)
	}
	if !got.NextRunAt.Equal(nextRunAt) {
		t.Fatalf("NextRunAt = %v, want %v", got.NextRunAt, nextRunAt)
	}

	claimed, err = repos.Schedule.ClaimRun(ctx, projectID, sc.ID, expectedAt, lastRunAt.Add(time.Minute), nextRunAt.Add(time.Hour))
	if err != nil {
		t.Fatalf("ClaimRun stale expectedAt: %v", err)
	}
	if claimed {
		t.Fatal("ClaimRun stale expectedAt = true, want false")
	}
	got, err = repos.Schedule.Get(ctx, projectID, sc.ID)
	if err != nil {
		t.Fatalf("Get after stale ClaimRun: %v", err)
	}
	if got.LastRunAt == nil || !got.LastRunAt.Equal(lastRunAt) || !got.NextRunAt.Equal(nextRunAt) {
		t.Fatalf("stale ClaimRun mutated schedule: last=%v next=%v", got.LastRunAt, got.NextRunAt)
	}

	if err := repos.Schedule.SetEnabled(ctx, projectID, sc.ID, false); err != nil {
		t.Fatalf("SetEnabled false: %v", err)
	}
	claimed, err = repos.Schedule.ClaimRun(ctx, projectID, sc.ID, nextRunAt, lastRunAt.Add(time.Minute), nextRunAt.Add(time.Hour))
	if err != nil {
		t.Fatalf("ClaimRun disabled: %v", err)
	}
	if claimed {
		t.Fatal("ClaimRun disabled = true, want false")
	}
}

func TestScheduleAdvanceNextRunDoesNotTouchLastRunAt(t *testing.T) {
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	ctx := context.Background()
	const projectID = "schedule-advance"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}

	lastRunAt := time.Date(2026, 6, 28, 0, 55, 0, 0, time.UTC)
	expectedAt := time.Date(2026, 6, 28, 1, 0, 0, 0, time.UTC)
	nextRunAt := time.Date(2026, 6, 28, 2, 0, 0, 0, time.UTC)
	sc := &schedule.Schedule{
		ProjectID:    projectID,
		ID:           "sch-skip",
		PipelineYAML: "metadata:\n  name: x\n",
		Name:         "skip",
		ScheduleType: "cron",
		CronExpr:     "0 * * * *",
		Enabled:      true,
		LastRunAt:    &lastRunAt,
		NextRunAt:    expectedAt,
		CreatedAt:    time.Now().UTC(),
		UpdatedAt:    time.Now().UTC(),
	}
	if err := repos.Schedule.Create(ctx, sc); err != nil {
		t.Fatalf("Create: %v", err)
	}

	ok, err := repos.Schedule.AdvanceNextRun(ctx, projectID, sc.ID, expectedAt, nextRunAt)
	if err != nil {
		t.Fatalf("AdvanceNextRun: %v", err)
	}
	if !ok {
		t.Fatal("AdvanceNextRun = false, want true")
	}
	got, err := repos.Schedule.Get(ctx, projectID, sc.ID)
	if err != nil {
		t.Fatalf("Get after AdvanceNextRun: %v", err)
	}
	if got.LastRunAt == nil || !got.LastRunAt.Equal(lastRunAt) {
		t.Fatalf("LastRunAt = %v, want unchanged %v", got.LastRunAt, lastRunAt)
	}
	if !got.NextRunAt.Equal(nextRunAt) {
		t.Fatalf("NextRunAt = %v, want %v", got.NextRunAt, nextRunAt)
	}

	ok, err = repos.Schedule.AdvanceNextRun(ctx, projectID, sc.ID, expectedAt, nextRunAt.Add(time.Hour))
	if err != nil {
		t.Fatalf("AdvanceNextRun stale expectedAt: %v", err)
	}
	if ok {
		t.Fatal("AdvanceNextRun stale expectedAt = true, want false")
	}
}

func TestScheduleClaimOneShotRun(t *testing.T) {
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	ctx := context.Background()
	const projectID = "schedule-oneshot"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}

	expectedAt := time.Date(2026, 6, 28, 1, 0, 0, 0, time.UTC)
	lastRunAt := time.Date(2026, 6, 28, 1, 0, 3, 0, time.UTC)
	sc := &schedule.Schedule{
		ProjectID:    projectID,
		ID:           "sch-once",
		PipelineYAML: "metadata:\n  name: x\n",
		Name:         "once",
		ScheduleType: "once",
		Enabled:      true,
		NextRunAt:    expectedAt,
		CreatedAt:    time.Now().UTC(),
		UpdatedAt:    time.Now().UTC(),
	}
	if err := repos.Schedule.Create(ctx, sc); err != nil {
		t.Fatalf("Create: %v", err)
	}

	ok, err := repos.Schedule.ClaimOneShotRun(ctx, projectID, sc.ID, expectedAt, lastRunAt)
	if err != nil {
		t.Fatalf("ClaimOneShotRun: %v", err)
	}
	if !ok {
		t.Fatal("ClaimOneShotRun = false, want true")
	}
	got, err := repos.Schedule.Get(ctx, projectID, sc.ID)
	if err != nil {
		t.Fatalf("Get after ClaimOneShotRun: %v", err)
	}
	if got.Enabled {
		t.Fatal("Enabled = true, want false after one-shot claim")
	}
	if got.LastRunAt == nil || !got.LastRunAt.Equal(lastRunAt) {
		t.Fatalf("LastRunAt = %v, want %v", got.LastRunAt, lastRunAt)
	}
	// The requested run time stays recorded (it is what "Scheduled At"
	// shows); LastRunAt says when it actually fired.
	if !got.NextRunAt.Equal(expectedAt) {
		t.Fatalf("NextRunAt = %v, want the requested %v", got.NextRunAt, expectedAt)
	}

	ok, err = repos.Schedule.ClaimOneShotRun(ctx, projectID, sc.ID, expectedAt, lastRunAt.Add(time.Minute))
	if err != nil {
		t.Fatalf("ClaimOneShotRun second call: %v", err)
	}
	if ok {
		t.Fatal("ClaimOneShotRun second call = true, want false")
	}
}

func TestTemplateReferences_SQLite(t *testing.T) {
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	repotest.TemplateReferenceSuite(t, repos.Project, repos.PipelineTemplate, repos.Schedule, repos.Run)
}

func TestUploads_SQLite(t *testing.T) {
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	repotest.UploadSuite(t, repos.Project, repos.Upload)
}

func TestProjectScope_SQLite(t *testing.T) {
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	repotest.ViewerRepoSuite(t, repos.Project, repos.Viewer)
	projectID := "notebook-scope"
	if err := repos.Project.Create(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
	repotest.NotebookMarkStoppingSuite(t, repos.Notebook, projectID)
	repotest.ProjectDeleteSuite(t, repotest.ProjectDeleteRepos{
		Projects: repos.Project, Runs: repos.Run, Steps: repos.Step, Schedules: repos.Schedule, Services: repos.Serving,
		Notebooks: repos.Notebook, Volumes: repos.NotebookVolume, Templates: repos.PipelineTemplate, Uploads: repos.Upload, Viewers: repos.Viewer,
	})
}

func TestProjectCreatedAt_SQLite(t *testing.T) {
	repos, err := store.OpenExecution(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	repotest.ProjectCreatedAtSuite(t, repos.Project)
}
