package repotest

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/schedule"
)

// ScheduleRepoSuite is what every schedule repository does: it reads back what it
// wrote, and a run that is due is claimed once.
func ScheduleRepoSuite(t *testing.T, projects project.ExecutionRepository, schedules schedule.Repository) {
	t.Run("times", func(t *testing.T) { scheduleTimes(t, projects, schedules) })
	t.Run("max runs", func(t *testing.T) { scheduleMaxRuns(t, projects, schedules) })
	t.Run("due", func(t *testing.T) { scheduleDue(t, projects, schedules) })
	t.Run("claim", func(t *testing.T) { scheduleClaim(t, projects, schedules) })
	t.Run("advance", func(t *testing.T) { scheduleAdvance(t, projects, schedules) })
	t.Run("once", func(t *testing.T) { scheduleOnce(t, projects, schedules) })
}

// scheduleTimes verifies that time.Time values stored via ClaimRun
// are correctly read back by ListEnabled. A failed round-trip would cause
// LoadFromRepo to see a wrong NextRunAt after server restart.
func scheduleTimes(t *testing.T, projects project.ExecutionRepository, schedules schedule.Repository) {
	ctx := context.Background()
	if err := projects.Create(ctx, "p1"); err != nil {
		t.Fatal(err)
	}

	nextRunAt := time.Date(2026, 6, 27, 11, 0, 0, 0, time.UTC) // 20:00 KST
	sc := &schedule.Schedule{
		ProjectID: "p1", ID: "sch-rt", Name: "rt", PipelineYAML: "metadata:\n  name: rt\n",
		ScheduleType: "cron", CronExpr: "0 * * * *",
		Enabled: true, NextRunAt: nextRunAt,
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	if err := schedules.Create(ctx, sc); err != nil {
		t.Fatalf("Create: %v", err)
	}

	enabled, err := schedules.ListEnabled(ctx)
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
	claimed, err := schedules.ClaimRun(ctx, "p1", "sch-rt", nextRunAt, time.Now().UTC(), nextAfter)
	if err != nil {
		t.Fatalf("ClaimRun: %v", err)
	}
	if !claimed {
		t.Fatal("ClaimRun: expected to claim, got false")
	}

	enabled2, err := schedules.ListEnabled(ctx)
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

func scheduleMaxRuns(t *testing.T, projects project.ExecutionRepository, schedules schedule.Repository) {
	ctx := context.Background()
	if err := projects.Create(ctx, "p1"); err != nil {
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
	if err := schedules.Create(ctx, sc); err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := schedules.Get(ctx, "p1", "sch-max")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.MaxRuns != 3 {
		t.Fatalf("MaxRuns = %d, want 3", got.MaxRuns)
	}

	// Only a schedule with a limit is listed.
	for limit, want := range map[int]int{5: 1, 0: 0} {
		if err := schedules.SetMaxRuns(ctx, "p1", "sch-max", limit); err != nil {
			t.Fatal(err)
		}
		limited, err := schedules.ListWithMaxRuns(ctx)
		if err != nil || len(limited) != want || want == 1 && limited[0].MaxRuns != limit {
			t.Fatalf("ListWithMaxRuns with a limit of %d = %+v, %v; want %d", limit, limited, err, want)
		}
	}
}

func scheduleClaim(t *testing.T, projects project.ExecutionRepository, schedules schedule.Repository) {
	ctx := context.Background()
	const projectID = "schedule-atomic"
	if err := projects.Create(ctx, projectID); err != nil {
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
	if err := schedules.Create(ctx, sc); err != nil {
		t.Fatalf("Create: %v", err)
	}

	claimed, err := schedules.ClaimRun(ctx, projectID, sc.ID, expectedAt, lastRunAt, nextRunAt)
	if err != nil {
		t.Fatalf("ClaimRun: %v", err)
	}
	if !claimed {
		t.Fatal("ClaimRun = false, want true")
	}
	got, err := schedules.Get(ctx, projectID, sc.ID)
	if err != nil {
		t.Fatalf("Get after ClaimRun: %v", err)
	}
	if got.LastRunAt == nil || !got.LastRunAt.Equal(lastRunAt) {
		t.Fatalf("LastRunAt = %v, want %v", got.LastRunAt, lastRunAt)
	}
	if !got.NextRunAt.Equal(nextRunAt) {
		t.Fatalf("NextRunAt = %v, want %v", got.NextRunAt, nextRunAt)
	}

	claimed, err = schedules.ClaimRun(ctx, projectID, sc.ID, expectedAt, lastRunAt.Add(time.Minute), nextRunAt.Add(time.Hour))
	if err != nil {
		t.Fatalf("ClaimRun stale expectedAt: %v", err)
	}
	if claimed {
		t.Fatal("ClaimRun stale expectedAt = true, want false")
	}
	got, err = schedules.Get(ctx, projectID, sc.ID)
	if err != nil {
		t.Fatalf("Get after stale ClaimRun: %v", err)
	}
	if got.LastRunAt == nil || !got.LastRunAt.Equal(lastRunAt) || !got.NextRunAt.Equal(nextRunAt) {
		t.Fatalf("stale ClaimRun mutated schedule: last=%v next=%v", got.LastRunAt, got.NextRunAt)
	}

	if err := schedules.SetEnabled(ctx, projectID, sc.ID, false); err != nil {
		t.Fatalf("SetEnabled false: %v", err)
	}
	claimed, err = schedules.ClaimRun(ctx, projectID, sc.ID, nextRunAt, lastRunAt.Add(time.Minute), nextRunAt.Add(time.Hour))
	if err != nil {
		t.Fatalf("ClaimRun disabled: %v", err)
	}
	if claimed {
		t.Fatal("ClaimRun disabled = true, want false")
	}
}

func scheduleAdvance(t *testing.T, projects project.ExecutionRepository, schedules schedule.Repository) {
	ctx := context.Background()
	const projectID = "schedule-advance"
	if err := projects.Create(ctx, projectID); err != nil {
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
	if err := schedules.Create(ctx, sc); err != nil {
		t.Fatalf("Create: %v", err)
	}

	ok, err := schedules.AdvanceNextRun(ctx, projectID, sc.ID, expectedAt, nextRunAt)
	if err != nil {
		t.Fatalf("AdvanceNextRun: %v", err)
	}
	if !ok {
		t.Fatal("AdvanceNextRun = false, want true")
	}
	got, err := schedules.Get(ctx, projectID, sc.ID)
	if err != nil {
		t.Fatalf("Get after AdvanceNextRun: %v", err)
	}
	if got.LastRunAt == nil || !got.LastRunAt.Equal(lastRunAt) {
		t.Fatalf("LastRunAt = %v, want unchanged %v", got.LastRunAt, lastRunAt)
	}
	if !got.NextRunAt.Equal(nextRunAt) {
		t.Fatalf("NextRunAt = %v, want %v", got.NextRunAt, nextRunAt)
	}

	ok, err = schedules.AdvanceNextRun(ctx, projectID, sc.ID, expectedAt, nextRunAt.Add(time.Hour))
	if err != nil {
		t.Fatalf("AdvanceNextRun stale expectedAt: %v", err)
	}
	if ok {
		t.Fatal("AdvanceNextRun stale expectedAt = true, want false")
	}
}

func scheduleOnce(t *testing.T, projects project.ExecutionRepository, schedules schedule.Repository) {
	ctx := context.Background()
	const projectID = "schedule-oneshot"
	if err := projects.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}

	// "Now" on Linux has nanoseconds, which PostgreSQL does not keep.
	expectedAt := time.Date(2026, 6, 28, 1, 0, 0, 91_627_624, time.UTC)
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
	if err := schedules.Create(ctx, sc); err != nil {
		t.Fatalf("Create: %v", err)
	}

	ok, err := schedules.ClaimOneShotRun(ctx, projectID, sc.ID, expectedAt, lastRunAt)
	if err != nil {
		t.Fatalf("ClaimOneShotRun: %v", err)
	}
	if !ok {
		t.Fatal("ClaimOneShotRun = false, want true")
	}
	got, err := schedules.Get(ctx, projectID, sc.ID)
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
	if got.NextRunAt.Sub(expectedAt).Abs() > time.Microsecond {
		t.Fatalf("NextRunAt = %v, want the requested %v", got.NextRunAt, expectedAt)
	}

	ok, err = schedules.ClaimOneShotRun(ctx, projectID, sc.ID, expectedAt, lastRunAt.Add(time.Minute))
	if err != nil {
		t.Fatalf("ClaimOneShotRun second call: %v", err)
	}
	if ok {
		t.Fatal("ClaimOneShotRun second call = true, want false")
	}
}

func scheduleDue(t *testing.T, projects project.ExecutionRepository, schedules schedule.Repository) {
	ctx := context.Background()
	const projectID = "schedule-due"
	if err := projects.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	// Long ago, so that no schedule of another test is due.
	now := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC)
	for id, sc := range map[string]schedule.Schedule{
		"past": {NextRunAt: now.Add(-time.Second), Enabled: true}, "now": {NextRunAt: now, Enabled: true},
		"later": {NextRunAt: now.Add(time.Second), Enabled: true}, "off": {NextRunAt: now.Add(-time.Second)},
	} {
		sc.ID, sc.Name, sc.ProjectID, sc.PipelineYAML, sc.ScheduleType, sc.CreatedAt, sc.UpdatedAt = id, id, projectID, "metadata:\n  name: x\n", "cron", now, now
		if err := schedules.Create(ctx, &sc); err != nil {
			t.Fatal(err)
		}
	}
	// The same moment in another time zone.
	due, err := schedules.ListDue(ctx, now.In(time.FixedZone("KST", 9*3600)))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, sc := range due {
		ids = append(ids, sc.ID)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"now", "past"}) {
		t.Fatalf("due = %v, want now and past", ids)
	}
}
