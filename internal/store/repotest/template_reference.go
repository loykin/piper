package repotest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/loykin/piper/pkg/pipeline/run"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/schedule"
	"github.com/loykin/piper/pkg/template"
)

// TemplateReferenceSuite proves the database enforces template references
// (docs/design/project-isolation.md §2.2): a schedule holds exactly one of
// pipeline_yaml or template_version_id, its version reference blocks the
// version's delete (ErrVersionInUse), runs record the version without a
// foreign key, and a project delete still removes both tables' rows.
func TemplateReferenceSuite(t *testing.T, projects project.Repository, templates template.Repository, schedules schedule.Repository, runs run.Repository) {
	t.Helper()
	ctx := context.Background()
	projectID := "tpl-ref-" + uuid.NewString()[:8]
	if err := projects.Create(ctx, &project.Project{ID: projectID, Name: projectID}); err != nil {
		t.Fatalf("Create project: %v", err)
	}
	version := &template.Template{ProjectID: projectID, Name: "nb", Version: 1, YAML: "metadata:\n  name: nb\n", SnapshotID: "snap-1", Tags: []string{}}
	if err := templates.Create(ctx, version); err != nil {
		t.Fatalf("Create version: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	newSchedule := func(id, yaml, versionID string) *schedule.Schedule {
		return &schedule.Schedule{
			ID: id, ProjectID: projectID, Name: id, PipelineYAML: yaml, VersionID: versionID,
			ScheduleType: "cron", CronExpr: "0 * * * *", ParamsJSON: "{}", Enabled: true,
			NextRunAt: now, CreatedAt: now, UpdatedAt: now,
		}
	}

	if err := schedules.Create(ctx, newSchedule("sch-version", "", version.ID)); err != nil {
		t.Fatalf("Create version schedule: %v", err)
	}
	if err := schedules.Create(ctx, newSchedule("sch-raw", "metadata:\n  name: raw\n", "")); err != nil {
		t.Fatalf("Create raw schedule: %v", err)
	}
	if raw, err := schedules.Get(ctx, projectID, "sch-raw"); err != nil || raw == nil || raw.VersionID != "" {
		t.Fatalf("raw schedule = %+v, %v; want no version", raw, err)
	}
	for name, sc := range map[string]*schedule.Schedule{
		"both":    newSchedule("sch-both", "metadata:\n  name: x\n", version.ID),
		"neither": newSchedule("sch-neither", "", ""),
		"unknown": newSchedule("sch-unknown", "", "no-such-version"),
	} {
		if err := schedules.Create(ctx, sc); err == nil {
			t.Errorf("Create schedule with %s source: want a constraint error", name)
		}
	}

	if err := templates.Delete(ctx, projectID, version.ID); !errors.Is(err, template.ErrVersionInUse) {
		t.Fatalf("Delete referenced version = %v, want ErrVersionInUse", err)
	}
	found, err := schedules.FindByTemplateVersion(ctx, projectID, version.ID)
	if err != nil || found == nil || found.ID != "sch-version" {
		t.Fatalf("FindByTemplateVersion = %+v, %v", found, err)
	}

	r := &run.Run{ID: "run-1", ProjectID: projectID, PipelineName: "nb", Status: run.StatusSuccess, StartedAt: now,
		PipelineYAML: version.YAML, ParamsJSON: "{}", TemplateVersionID: version.ID}
	if err := runs.Create(ctx, r); err != nil {
		t.Fatalf("Create run: %v", err)
	}
	if got, err := runs.Get(ctx, projectID, r.ID); err != nil || got == nil || got.TemplateVersionID != version.ID {
		t.Fatalf("run = %+v, %v; want template_version_id %q", got, err, version.ID)
	}

	// With the schedule gone the version deletes; the run keeps its
	// reference and its YAML (it is not a foreign key).
	if err := schedules.Delete(ctx, projectID, "sch-version"); err != nil {
		t.Fatalf("Delete schedule: %v", err)
	}
	if err := templates.Delete(ctx, projectID, version.ID); err != nil {
		t.Fatalf("Delete unreferenced version: %v", err)
	}
	if got, err := runs.Get(ctx, projectID, r.ID); err != nil || got == nil || got.TemplateVersionID != version.ID || got.PipelineYAML != version.YAML {
		t.Fatalf("run after version delete = %+v, %v", got, err)
	}

	// A project delete cascades a version and the schedule that references
	// it in one statement.
	again := &template.Template{ProjectID: projectID, Name: "nb", Version: 2, YAML: "metadata:\n  name: nb\n", Tags: []string{}}
	if err := templates.Create(ctx, again); err != nil {
		t.Fatalf("Create version 2: %v", err)
	}
	if err := schedules.Create(ctx, newSchedule("sch-again", "", again.ID)); err != nil {
		t.Fatalf("Create schedule 2: %v", err)
	}
	if err := projects.Delete(ctx, projectID); err != nil {
		t.Fatalf("Delete project with a referenced version: %v", err)
	}
	if got, err := templates.Get(ctx, projectID, again.ID); err != nil || got != nil {
		t.Fatalf("version after project delete = %+v, %v", got, err)
	}
	if got, err := schedules.Get(ctx, projectID, "sch-again"); err != nil || got != nil {
		t.Fatalf("schedule after project delete = %+v, %v", got, err)
	}
}
