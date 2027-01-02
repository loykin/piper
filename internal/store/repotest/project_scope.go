package repotest

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/template"
	"github.com/loykin/piper/internal/tensorboard"
)

// ProjectDeleteRepos is the set of project-owned repositories
// ProjectDeleteSuite seeds.
type ProjectDeleteRepos struct {
	Projects     project.ExecutionRepository
	Runs         run.Repository
	Steps        run.StepRepository
	Schedules    schedule.Repository
	Services     serving.Repository
	TensorBoards tensorboard.Repository
	Notebooks    notebook.Repository
	Volumes      notebook.VolumeRepository
	Templates    template.Repository
}

// ProjectDeleteSuite proves project delete is "rows" at the database:
// deleting the project row removes every project-owned row through ON
// DELETE CASCADE, and another project's rows stay
// (docs/playbooks/backend/deletion.md).
func ProjectDeleteSuite(t *testing.T, r ProjectDeleteRepos) {
	t.Helper()
	ctx := context.Background()
	gone := "delete-gone-" + uuid.NewString()[:8]
	kept := "delete-kept-" + uuid.NewString()[:8]
	now := time.Now().UTC().Truncate(time.Second)
	for _, id := range []string{gone, kept} {
		if err := r.Projects.Create(ctx, id); err != nil {
			t.Fatalf("Create project %s: %v", id, err)
		}
		_, serviceErr := r.Services.Add(ctx, &serving.Service{ProjectID: id, Name: "svc", Status: serving.StatusStopped})
		tpl := &template.Template{ProjectID: id, ID: "tpl-" + id, Name: "p", Version: 1, YAML: "metadata:\n  name: p\n", Tags: []string{}}
		for name, err := range map[string]error{
			"run":         r.Runs.Create(ctx, &run.Run{ID: "run-" + id, ProjectID: id, PipelineName: "p", Status: run.StatusSuccess, StartedAt: now}),
			"step":        r.Steps.Upsert(ctx, &run.Step{ProjectID: id, RunID: "run-" + id, StepName: "train", Status: "success"}),
			"template":    r.Templates.Create(ctx, tpl),
			"service":     serviceErr,
			"tensorboard": r.TensorBoards.Create(ctx, &tensorboard.TensorBoard{ProjectID: id, Name: "tb", Status: tensorboard.StatusStopped}),
			"notebook":    r.Notebooks.Create(ctx, &notebook.NotebookServer{ProjectID: id, Name: "nb", Status: notebook.StatusStopped}),
			"volume":      r.Volumes.Create(ctx, &notebook.NotebookVolume{ProjectID: id, ID: "vol-" + id, Label: "v", Status: notebook.VolumeStatusReleased}),
		} {
			if err != nil {
				t.Fatalf("Create %s in %s: %v", name, id, err)
			}
		}
		if err := r.Schedules.Create(ctx, &schedule.Schedule{ProjectID: id, ID: "sch-" + id, Name: "s", VersionID: tpl.ID,
			ScheduleType: "cron", CronExpr: "0 * * * *", ParamsJSON: "{}", NextRunAt: now, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatalf("Create schedule in %s: %v", id, err)
		}
	}

	if err := r.Projects.Delete(ctx, gone); err != nil {
		t.Fatalf("Delete project: %v", err)
	}

	for _, id := range []string{gone, kept} {
		want := id == kept
		rn, _ := r.Runs.Get(ctx, id, "run-"+id)
		steps, _ := r.Steps.List(ctx, id, "run-"+id)
		sc, _ := r.Schedules.Get(ctx, id, "sch-"+id)
		svc, _ := r.Services.Get(ctx, id, "svc")
		tb, _ := r.TensorBoards.Get(ctx, id, "tb")
		nb, _ := r.Notebooks.Get(ctx, id, "nb")
		vol, _ := r.Volumes.Get(ctx, id, "vol-"+id)
		tpl, _ := r.Templates.Get(ctx, id, "tpl-"+id)
		for name, present := range map[string]bool{
			"run": rn != nil, "step": len(steps) == 1, "schedule": sc != nil, "service": svc != nil, "tensorboard": tb != nil, "notebook": nb != nil,
			"volume": vol != nil, "template": tpl != nil,
		} {
			if present != want {
				t.Errorf("%s %s present = %v, want %v", id, name, present, want)
			}
		}
	}
}
