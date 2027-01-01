package storetest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/loykin/piper/internal/integration/mlflow"
	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/rundelete"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/statsstore"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/tensorboard"
)

const day = 24 * time.Hour

// seedRun stores a run that ended daysAgo; 0 is one still running.
func seedRun(t *testing.T, repos *execstore.Repos, r run.Run, daysAgo int) {
	t.Helper()
	at := time.Now().UTC().Add(-time.Duration(daysAgo) * day)
	status := r.Status
	r.Status, r.StartedAt = run.StatusRunning, at
	if r.PipelineName == "" {
		r.PipelineName = "p-" + r.ID
	}
	if err := repos.Run.Create(t.Context(), &r); err != nil {
		t.Fatal(err)
	}
	if err := repos.Step.Upsert(t.Context(), &run.Step{ProjectID: r.ProjectID, RunID: r.ID, StepName: "s", Status: run.StepDone}); err != nil {
		t.Fatal(err)
	}
	if daysAgo > 0 {
		if status == "" {
			status = run.StatusFailed
		}
		if ok, err := repos.Run.FinalizeStatusCAS(t.Context(), r.ProjectID, r.ID, status, &at); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
}

// deletions is every run of the project with its deletion, "gone" runs left out.
func deletions(t *testing.T, repos *execstore.Repos, projectID string) string {
	t.Helper()
	page, err := repos.Run.List(t.Context(), projectID, run.RunFilter{Query: listing.Query{}})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range page.Items {
		out = append(out, r.ID+":"+r.Deletion)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func project(t *testing.T, repos *execstore.Repos, ids ...string) {
	t.Helper()
	for _, p := range ids {
		if err := repos.Project.Create(t.Context(), p); err != nil {
			t.Fatal(err)
		}
	}
}

func service(t *testing.T, repos *execstore.Repos, projectID, name, runID string) {
	t.Helper()
	if err := repos.Serving.Upsert(t.Context(), &serving.Service{ProjectID: projectID, Name: name, RunID: runID, Artifact: "s/m", Status: serving.StatusStopped, YAML: "x"}); err != nil {
		t.Fatal(err)
	}
}

// Deletion checks the marks of runs and what they lead to.
func Deletion(t *testing.T, repos *execstore.Repos) {
	ctx := context.Background()
	now := time.Now().UTC()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(projectID, want string) {
		t.Helper()
		if got := deletions(t, repos, projectID); got != want {
			t.Fatalf("runs = %s\nwant   %s", got, want)
		}
	}
	mark := func(projectID string, due run.Due, limit, want int) {
		t.Helper()
		if n, err := repos.MarkDue(ctx, projectID, due, limit); err != nil || n != want {
			t.Fatalf("marked %d, %v; want %d", n, err, want)
		}
	}

	project(t, repos, "del-a", "del-b")
	for id, age := range map[string]int{"going": 0, "new": 1, "mid": 10, "old": 40, "older": 50, "served": 60, "shown": 60} {
		seedRun(t, repos, run.Run{ProjectID: "del-a", ID: id}, age)
	}
	seedRun(t, repos, run.Run{ProjectID: "del-b", ID: "old"}, 40)
	service(t, repos, "del-a", "svc", "served")
	seedRun(t, repos, run.Run{ProjectID: "del-b", ID: "older"}, 50)
	service(t, repos, "del-b", "svc", "older") // of another project
	must(repos.TensorBoard.Create(ctx, &tensorboard.TensorBoard{ProjectID: "del-a", Name: "tb", RunID: "shown", Status: tensorboard.StatusStopped}))

	mark("del-a", run.Due{}, 10, 0)
	mark("del-a", run.Due{Runs: now.Add(-30 * day)}, 1, 1)
	want("del-a", "going: mid: new: old: older:run served: shown:")
	mark("del-a", run.Due{Runs: now.Add(-45 * day), Files: now.Add(-5 * day)}, 10, 2)
	want("del-a", "going: mid:files new: old:files older:run served: shown:")

	marked, err := repos.Deleting(ctx, "del-a", "", 10)
	if err != nil || fmt.Sprint(marked) != "[{mid files} {old files} {older run}]" {
		t.Fatalf("deleting = %v, %v", marked, err)
	}
	if rest, err := repos.Deleting(ctx, "del-a", "mid", 1); err != nil || fmt.Sprint(rest) != "[{old files}]" {
		t.Fatalf("deleting after mid = %v, %v", rest, err)
	}
	// Only a run whose files are gone is done, and only a marked row goes.
	must(repos.FilesDeleted(ctx, "del-a", "mid", now))
	must(repos.FilesDeleted(ctx, "del-a", "new", now))
	must(repos.DeleteRun(ctx, "del-a", "old"))
	want("del-a", "going: mid:files_done new: old:files older:run served: shown:")
	if r, err := repos.Run.Get(ctx, "del-a", "mid"); err != nil || r.FilesDeletedAt == nil || r.FilesDeletedAt.Sub(now).Abs() > time.Second {
		t.Fatalf("mid = %+v, %v", r, err)
	}
	// What lost its files still goes when it is due itself; nothing is marked twice.
	mark("del-a", run.Due{Files: now.Add(-5 * day)}, 10, 0)
	mark("del-a", run.Due{Runs: now.Add(-5 * day)}, 10, 2)
	want("del-a", "going: mid:run new: old:run older:run served: shown:")
	if ok, err := repos.Run.ReopenFailed(ctx, "del-a", "old"); err != nil || ok {
		t.Errorf("a marked run was reopened: %v", err)
	}
	// Nothing new may need the files of a marked run, or of one that is gone.
	for _, id := range []string{"mid", "old", "none"} {
		if err := repos.Serving.Upsert(ctx, &serving.Service{ProjectID: "del-a", Name: "late", RunID: id, Status: serving.StatusStopped}); !errors.Is(err, run.ErrDeleted) {
			t.Errorf("service of %s: %v", id, err)
		}
		if err := repos.TensorBoard.Create(ctx, &tensorboard.TensorBoard{ProjectID: "del-a", Name: "late", RunID: id, Status: tensorboard.StatusStopped}); !errors.Is(err, run.ErrDeleted) {
			t.Errorf("TensorBoard of %s: %v", id, err)
		}
	}

	// The row takes with it what is part of the run, and nothing of others.
	must(repos.Mlflow.CreateIntegration(ctx, &mlflow.MLflowIntegration{ID: "ml", ProjectID: "del-a", Name: "ml", TrackingURI: "http://x", ArtifactMode: "reference"}))
	for _, id := range []string{"old", "mid"} {
		must(repos.Mlflow.UpsertRunLink(ctx, &mlflow.MLflowRunLink{IntegrationID: "ml", ProjectID: "del-a", SourceType: "pipeline", SourceID: id, MLflowExperimentID: "1", MLflowRunID: "m"}))
	}
	must(repos.DeleteRun(ctx, "del-a", "old"))
	want("del-a", "going: mid:run new: older:run served: shown:")
	want("del-b", "old: older:")
	if steps, err := repos.Step.List(ctx, "del-a", "old"); err != nil || len(steps) != 0 {
		t.Errorf("steps = %v, %v", steps, err)
	}
	for id, there := range map[string]bool{"old": false, "mid": true} {
		if link, err := repos.Mlflow.GetRunLink(ctx, "ml", "del-a", "pipeline", id); err != nil || (link != nil) != there {
			t.Errorf("link of %s = %v, %v", id, link, err)
		}
	}

	// max_runs: the newest that ended keep their places, a held one takes one.
	project(t, repos, "del-c")
	for id, age := range map[string]int{"r0": 0, "r1": 1, "r2": 2, "r3": 3, "r4": 4, "r5": 5} {
		seedRun(t, repos, run.Run{ProjectID: "del-c", ID: id, ScheduleID: "sch"}, age)
	}
	seedRun(t, repos, run.Run{ProjectID: "del-c", ID: "x", ScheduleID: "other"}, 9)
	service(t, repos, "del-c", "svc", "r4")
	for _, wantN := range []int{1, 1, 0} {
		if n, err := repos.MarkOver(ctx, "del-c", "sch", 2, 1); err != nil || n != wantN {
			t.Fatalf("marked %d, %v; want %d", n, err, wantN)
		}
	}
	want("del-c", "r0: r1: r2: r3:run r4: r5:run x:")

	// Neither the newest success of a pipeline goes, nor a run marked Keep, which
	// takes no place of max_runs.
	project(t, repos, "del-d")
	for id, r := range map[string]struct {
		pipeline, status string
		age              int
	}{"a1": {"a", run.StatusSuccess, 9}, "a2": {"a", run.StatusSuccess, 8}, "a3": {"a", run.StatusFailed, 7}, "b1": {"b", run.StatusSuccess, 9}, "k1": {"a", run.StatusFailed, 6}} {
		seedRun(t, repos, run.Run{ProjectID: "del-d", ID: id, PipelineName: r.pipeline, ScheduleID: "sch", Status: r.status}, r.age)
	}
	must(repos.Run.SetKeep(ctx, "del-d", "k1", true))
	if n, err := repos.MarkOver(ctx, "del-d", "sch", 1, 10); err != nil || n != 1 {
		t.Fatalf("marked %d, %v; want 1", n, err)
	}
	want("del-d", "a1:run a2: a3: b1: k1:")
	mark("del-d", run.Due{Runs: now}, 10, 1)
	want("del-d", "a1:run a2: a3:run b1: k1:")
	if err := repos.Run.SetKeep(ctx, "del-d", "a1", true); !errors.Is(err, run.ErrDeleted) {
		t.Errorf("Keep of a run that is going: %v", err)
	}
	must(repos.Run.SetKeep(ctx, "del-d", "k1", false))
	mark("del-d", run.Due{Runs: now}, 10, 1)
	want("del-d", "a1:run a2: a3:run b1: k1:run")

	if s, err := repos.RetentionOf(ctx, "del-d"); err != nil || s != (rundelete.Setting{}) {
		t.Errorf("no row: %+v, %v", s, err)
	}
	never, week := 0, 7
	must(repos.SetRetention(ctx, "del-d", rundelete.Setting{FilesDays: &week, RunDays: &never}))
	if s, err := repos.RetentionOf(ctx, "del-d"); err != nil || *s.FilesDays != 7 || *s.RunDays != 0 {
		t.Errorf("row: %+v, %v", s, err)
	}
	must(repos.SetRetention(ctx, "del-d", rundelete.Setting{}))
	if s, err := repos.RetentionOf(ctx, "del-d"); err != nil || s != (rundelete.Setting{}) {
		t.Errorf("row after a second write: %+v, %v", s, err)
	}
	// The count says what a mark would do, and why the others stay.
	project(t, repos, "del-e")
	for id, age := range map[string]int{"old": 40, "mid": 10, "new": 1, "kept": 41, "used": 42} {
		seedRun(t, repos, run.Run{ProjectID: "del-e", ID: id}, age)
	}
	seedRun(t, repos, run.Run{ProjectID: "del-e", ID: "ok", Status: run.StatusSuccess}, 43)
	must(repos.Run.SetKeep(ctx, "del-e", "kept", true))
	service(t, repos, "del-e", "svc", "used")
	count, err := repos.CountDue(ctx, "del-e", run.Due{Runs: now.Add(-30 * day), Files: now.Add(-5 * day)})
	if err != nil || count.Runs != 1 || count.Files != 1 || count.Kept.Keep != 1 || count.Kept.InUse != 1 || count.Kept.Newest != 1 || count.Oldest == nil || now.Sub(*count.Oldest).Round(day) != 40*day {
		t.Errorf("count = %+v, %v", count, err)
	}
	if none, err := repos.CountDue(ctx, "del-e", run.Due{}); err != nil || none != (run.DueCount{}) {
		t.Errorf("nothing due = %+v, %v", none, err)
	}
	for id, want := range map[string]string{"kept": run.HeldByKeep, "used": run.HeldByUse, "ok": run.HeldByNewest, "old": "", "none": ""} {
		if by, err := repos.HeldBy(ctx, "del-e", id); err != nil || by != want {
			t.Errorf("%s is held by %q, %v; want %q", id, by, err, want)
		}
	}

	if got, err := repos.ServiceWithModel(ctx, "del-c", "s/m"); err != nil || got != "svc" {
		t.Errorf("ServiceWithModel = %q, %v", got, err)
	}
	if got, err := repos.ServiceWithModel(ctx, "del-c", "upload:x"); err != nil || got != "" {
		t.Errorf("ServiceWithModel = %q, %v", got, err)
	}
}

// DeletionOfManyMetrics deletes a run and a project with more metrics than one
// statement takes, and nothing of others.
func DeletionOfManyMetrics(t *testing.T, repos *execstore.Repos) {
	project(t, repos, "many", "others")
	count := func(projectID, runID string) (n int) {
		t.Helper()
		q := statsstore.MetricQuery{ProjectID: projectID, RunID: runID, Limit: 1000}
		for {
			page, err := repos.Stats.QueryMetrics(t.Context(), q)
			if err != nil {
				t.Fatal(err)
			}
			if n += len(page.Points); page.NextCursor == "" {
				return n
			}
			q.Cursor = page.NextCursor
		}
	}
	const many = 2500
	for _, r := range []run.Run{{ProjectID: "many", ID: "a"}, {ProjectID: "many", ID: "b"}, {ProjectID: "others", ID: "a"}} {
		seedRun(t, repos, r, 40)
		points := make([]statsstore.MetricPoint, many)
		for i := range points {
			points[i] = statsstore.MetricPoint{ProjectID: r.ProjectID, RunID: r.ID, StepName: "s", Key: "k", Value: float64(i), Ts: time.Now()}
		}
		if err := repos.Stats.AppendMetrics(t.Context(), points); err != nil {
			t.Fatal(err)
		}
	}
	// A run that is not marked keeps all.
	if err := repos.DeleteRun(t.Context(), "many", "a"); err != nil || count("many", "a") != many {
		t.Fatalf("a run without a mark has %d metrics, %v", count("many", "a"), err)
	}
	if err := repos.Executor().Run(t.Context(), store.PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.ExecContext(ctx, `UPDATE runs SET deletion='run' WHERE project_id='many' AND id='a'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := repos.DeleteRun(t.Context(), "many", "a"); err != nil || count("many", "a") != 0 || count("many", "b") != many || count("others", "a") != many {
		t.Fatalf("after the run: %d, beside it %d, in another project %d, %v", count("many", "a"), count("many", "b"), count("others", "a"), err)
	}
	if err := repos.DeleteProject(t.Context(), "many"); err != nil || count("many", "b") != 0 || count("others", "a") != many {
		t.Fatalf("after the project: %d, in another %d, %v", count("many", "b"), count("others", "a"), err)
	}
	if got := deletions(t, repos, "many"); got != "" {
		t.Fatalf("runs left: %s", got)
	}
}
