package repotest

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/loykin/piper/pkg/notebook"
	"github.com/loykin/piper/pkg/pipeline/run"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/schedule"
	"github.com/loykin/piper/pkg/serving"
	"github.com/loykin/piper/pkg/template"
	"github.com/loykin/piper/pkg/upload"
	"github.com/loykin/piper/pkg/viewer"
)

// ViewerRepoSuite proves the viewers table is project-scoped
// (docs/design/project-isolation.md §3): Get, UpdateStatus and Delete with
// another project's id read as missing and change nothing, ListExpired rows
// carry their ProjectID, and a project delete cascades the project's rows
// (A10).
func ViewerRepoSuite(t *testing.T, projects project.Repository, viewers viewer.Repository) {
	t.Helper()
	ctx := context.Background()
	projectA := "viewer-a-" + uuid.NewString()[:8]
	projectB := "viewer-b-" + uuid.NewString()[:8]
	for _, id := range []string{projectA, projectB} {
		if err := projects.Create(ctx, &project.Project{ID: id, Name: id}); err != nil {
			t.Fatalf("Create project %s: %v", id, err)
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	expired := now.Add(-time.Minute)
	v := &viewer.Viewer{ID: "viewer-" + projectA, ProjectID: projectA, Type: "html", RunID: "run-1", StepName: "train", Artifact: "report",
		Status: viewer.StatusRunning, CreatedAt: now, UpdatedAt: now, ExpiresAt: &expired}
	if err := viewers.Create(ctx, v); err != nil {
		t.Fatalf("Create: %v", err)
	}

	if got, err := viewers.Get(ctx, projectB, v.ID); err != nil || got != nil {
		t.Fatalf("Get from another project = %+v, %v; want nil", got, err)
	}
	if err := viewers.UpdateStatus(ctx, projectB, v.ID, viewer.StatusFailed, "", 0, ""); err != nil {
		t.Fatal(err)
	}
	if err := viewers.Delete(ctx, projectB, v.ID); err != nil {
		t.Fatal(err)
	}
	got, err := viewers.Get(ctx, projectA, v.ID)
	if err != nil || got == nil || got.Status != viewer.StatusRunning {
		t.Fatalf("viewer after another project's writes = %+v, %v", got, err)
	}

	if err := viewers.UpdateStatus(ctx, projectA, v.ID, viewer.StatusRunning, "http://x", 7, "/tmp/w"); err != nil {
		t.Fatal(err)
	}
	if got, err := viewers.Get(ctx, projectA, v.ID); err != nil || got == nil || got.Endpoint != "http://x" || got.PID != 7 {
		t.Fatalf("viewer after UpdateStatus = %+v, %v", got, err)
	}
	list, err := viewers.ListExpired(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range list {
		if e.ID == v.ID {
			found = e.ProjectID == projectA
		}
	}
	if !found {
		t.Fatalf("ListExpired = %+v; want %s carrying project %s", list, v.ID, projectA)
	}

	if err := projects.Delete(ctx, projectA); err != nil {
		t.Fatalf("Delete project: %v", err)
	}
	if got, err := viewers.Get(ctx, projectA, v.ID); err != nil || got != nil {
		t.Fatalf("viewer after project delete = %+v, %v; want cascaded", got, err)
	}
}

// NotebookMarkStoppingSuite proves MarkStopping is a status-guarded write
// (docs/design/project-isolation.md §4, A6): it moves a live notebook to
// stopping and clears the reason, and leaves a failed or stopped notebook,
// and another project's notebook, as they are.
func NotebookMarkStoppingSuite(t *testing.T, repo notebook.Repository, projectID string) {
	t.Helper()
	ctx := context.Background()
	for _, nb := range []*notebook.NotebookServer{
		{ProjectID: projectID, Name: "nb-ms-running", Status: notebook.StatusRunning},
		{ProjectID: projectID, Name: "nb-ms-failed", Status: notebook.StatusFailed, Reason: "image pull failed"},
		{ProjectID: projectID, Name: "nb-ms-stopped", Status: notebook.StatusStopped},
	} {
		if err := repo.Create(ctx, nb); err != nil {
			t.Fatal(err)
		}
		if nb.Reason != "" {
			if err := repo.SetStatus(ctx, projectID, nb.Name, nb.Status, nb.Reason); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := repo.MarkStopping(ctx, "other-project", "nb-ms-running"); err != nil {
		t.Fatal(err)
	}
	if got, _ := repo.Get(ctx, projectID, "nb-ms-running"); got == nil || got.Status != notebook.StatusRunning {
		t.Fatalf("another project's MarkStopping changed the row: %+v", got)
	}
	for _, name := range []string{"nb-ms-running", "nb-ms-failed", "nb-ms-stopped"} {
		if err := repo.MarkStopping(ctx, projectID, name); err != nil {
			t.Fatalf("MarkStopping(%s): %v", name, err)
		}
	}
	for name, want := range map[string][2]string{
		"nb-ms-running": {notebook.StatusStopping, ""},
		"nb-ms-failed":  {notebook.StatusFailed, "image pull failed"},
		"nb-ms-stopped": {notebook.StatusStopped, ""},
	} {
		got, err := repo.Get(ctx, projectID, name)
		if err != nil || got == nil || got.Status != want[0] || got.Reason != want[1] {
			t.Errorf("%s after MarkStopping = %+v, %v; want status %q reason %q", name, got, err, want[0], want[1])
		}
	}
}

// ProjectDeleteRepos is the set of project-owned repositories
// ProjectDeleteSuite seeds.
type ProjectDeleteRepos struct {
	Projects  project.Repository
	Runs      run.Repository
	Steps     run.StepRepository
	Schedules schedule.Repository
	Services  serving.Repository
	Notebooks notebook.Repository
	Volumes   notebook.VolumeRepository
	Templates template.Repository
	Uploads   upload.Repository
	Viewers   viewer.Repository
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
		if err := r.Projects.Create(ctx, &project.Project{ID: id, Name: id}); err != nil {
			t.Fatalf("Create project %s: %v", id, err)
		}
		tpl := &template.Template{ProjectID: id, ID: "tpl-" + id, Name: "p", Version: 1, YAML: "metadata:\n  name: p\n", Tags: []string{}}
		exp := now.Add(time.Hour)
		for name, err := range map[string]error{
			"run":      r.Runs.Create(ctx, &run.Run{ID: "run-" + id, ProjectID: id, PipelineName: "p", Status: run.StatusSuccess, StartedAt: now}),
			"step":     r.Steps.Upsert(ctx, &run.Step{ProjectID: id, RunID: "run-" + id, StepName: "train", Status: "success"}),
			"template": r.Templates.Create(ctx, tpl),
			"service":  r.Services.Upsert(ctx, &serving.Service{ProjectID: id, Name: "svc", Status: serving.StatusStopped}),
			"notebook": r.Notebooks.Create(ctx, &notebook.NotebookServer{ProjectID: id, Name: "nb", Status: notebook.StatusStopped}),
			"volume":   r.Volumes.Create(ctx, &notebook.NotebookVolume{ProjectID: id, ID: "vol-" + id, Label: "v", Status: notebook.VolumeStatusReleased}),
			"upload":   r.Uploads.Create(ctx, &upload.Upload{ProjectID: id, ID: "up-" + id, Name: "model", CreatedAt: now}),
			"viewer": r.Viewers.Create(ctx, &viewer.Viewer{ID: "viewer-" + id, ProjectID: id, Type: "html", RunID: "run-" + id, StepName: "train",
				Artifact: "report", Status: viewer.StatusRunning, CreatedAt: now, UpdatedAt: now, ExpiresAt: &exp}),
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
		nb, _ := r.Notebooks.Get(ctx, id, "nb")
		vol, _ := r.Volumes.Get(ctx, id, "vol-"+id)
		tpl, _ := r.Templates.Get(ctx, id, "tpl-"+id)
		up, _ := r.Uploads.GetByName(ctx, id, "model")
		v, _ := r.Viewers.Get(ctx, id, "viewer-"+id)
		for name, present := range map[string]bool{
			"run": rn != nil, "step": len(steps) == 1, "schedule": sc != nil, "service": svc != nil, "notebook": nb != nil,
			"volume": vol != nil, "template": tpl != nil, "upload": up != nil, "viewer": v != nil,
		} {
			if present != want {
				t.Errorf("%s %s present = %v, want %v", id, name, present, want)
			}
		}
	}
}
