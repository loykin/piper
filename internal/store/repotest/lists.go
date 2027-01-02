package repotest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/template"
	"github.com/loykin/piper/internal/tensorboard"
)

// list is one list as the suite sees it: how to add a row and the names a
// query answers.
type list struct {
	add  func(project, name string) error
	read func(project string, q listing.Query) (listing.Page[string], error)
	sort string // a sort name that orders by the name
}

func names[T any](name func(T) string) func(listing.Page[T], error) (listing.Page[string], error) {
	return func(page listing.Page[T], err error) (listing.Page[string], error) {
		return listing.Map(page, name), err
	}
}

// ListSuite holds the rules every list of a project follows (listing.Query).
// All rows of a list get the same time, so its own order has only the key to
// tell them apart.
func ListSuite(t *testing.T, repos *execstore.Repos) {
	ctx := context.Background()
	const mine, other = "lists-a", "lists-b"
	for _, id := range []string{mine, other} {
		if err := repos.Project.Create(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Now().UTC().Truncate(time.Millisecond)
	id := func(project, name string) string { return project + "-" + strings.ToLower(name) }
	lists := map[string]list{
		"runs": {func(p, n string) error {
			return repos.Run.Create(ctx, &run.Run{ProjectID: p, ID: "run-" + fmt.Sprintf("%x", n), Name: n, Experiment: n, PipelineName: "zz", Status: run.StatusSuccess, StartedAt: at})
		}, func(p string, q listing.Query) (listing.Page[string], error) {
			return names(func(r *run.Run) string { return r.Name })(repos.Run.List(ctx, p, run.RunFilter{Query: q}))
		}, "name"},
		"experiments": {func(string, string) error { return nil }, func(p string, q listing.Query) (listing.Page[string], error) {
			return names(func(e run.ExperimentSummary) string { return e.Name })(repos.Run.ListExperiments(ctx, p, run.ExperimentFilter{Query: q}))
		}, "name"},
		"templates": {func(p, n string) error {
			return repos.PipelineTemplate.Create(ctx, &template.Template{ProjectID: p, Name: n, Version: 1, CreatedAt: at})
		}, func(p string, q listing.Query) (listing.Page[string], error) {
			return names(func(r *template.Template) string { return r.Name })(repos.PipelineTemplate.List(ctx, p, template.Filter{Query: q}))
		}, "name"},
		"schedules": {func(p, n string) error {
			return repos.Schedule.Create(ctx, &schedule.Schedule{ProjectID: p, ID: id(p, n), Name: n, PipelineYAML: "kind: Pipeline", ScheduleType: schedule.TypeCron, NextRunAt: at, CreatedAt: at, UpdatedAt: at})
		}, func(p string, q listing.Query) (listing.Page[string], error) {
			return names(func(r *schedule.Schedule) string { return r.Name })(repos.Schedule.List(ctx, p, q))
		}, "name"},
		"services": {func(p, n string) error {
			_, err := repos.Serving.Add(ctx, &serving.Service{ProjectID: p, Name: n, Status: serving.StatusRunning})
			return err
		}, func(p string, q listing.Query) (listing.Page[string], error) {
			return names(func(r *serving.Service) string { return r.Name })(repos.Serving.List(ctx, p, q))
		}, "name"},
		"service history": {func(p, n string) error {
			name := "ended-" + n
			if _, err := repos.Serving.Add(ctx, &serving.Service{ProjectID: p, Name: n, ID: name, Status: serving.StatusStopped}); err != nil {
				return err
			}
			return repos.Serving.Delete(ctx, p, n)
		}, func(p string, q listing.Query) (listing.Page[string], error) {
			return names(func(r *serving.ServiceHistory) string { return r.Name })(repos.Serving.ListHistory(ctx, p, q))
		}, "name"},
		"notebooks": {func(p, n string) error {
			return repos.Notebook.Create(ctx, &notebook.NotebookServer{ProjectID: p, Name: n, Status: notebook.StatusRunning, CreatedAt: at, UpdatedAt: at})
		}, func(p string, q listing.Query) (listing.Page[string], error) {
			return names(func(r *notebook.NotebookServer) string { return r.Name })(repos.Notebook.List(ctx, p, notebook.ServerFilter{Query: q}))
		}, "name"},
		"volumes": {func(p, n string) error {
			return repos.NotebookVolume.Create(ctx, &notebook.NotebookVolume{ProjectID: p, ID: id(p, n), Label: n, CreatedAt: at, UpdatedAt: at})
		}, func(p string, q listing.Query) (listing.Page[string], error) {
			return names(func(r *notebook.NotebookVolume) string { return r.Label })(repos.NotebookVolume.List(ctx, p, notebook.VolumeFilter{Query: q}))
		}, "label"},
		"tensorboards": {func(p, n string) error {
			return repos.TensorBoard.Create(ctx, &tensorboard.TensorBoard{ProjectID: p, Name: n, Status: tensorboard.StatusRunning, CreatedAt: at, UpdatedAt: at})
		}, func(p string, q listing.Query) (listing.Page[string], error) {
			return names(func(r *tensorboard.TensorBoard) string { return r.Name })(repos.TensorBoard.List(ctx, p, q))
		}, "name"},
	}
	// Bytewise order, which both databases have for these.
	all := []string{"a_b", "axb", "fit1", "fit2", "p100%", "p100x"}
	order := []string{"runs", "experiments", "templates", "schedules", "service history", "services", "notebooks", "volumes", "tensorboards"}
	if len(order) != len(lists) {
		t.Fatal("a list is not in the order")
	}
	for _, kind := range order {
		l := lists[kind]
		t.Run(kind, func(t *testing.T) {
			for _, name := range all {
				if err := l.add(mine, name); err != nil {
					t.Fatal(err)
				}
			}
			if err := l.add(other, "fit1"); err != nil {
				t.Fatal(err)
			}
			for what, tc := range map[string]struct {
				q     listing.Query
				want  []string
				total int
			}{
				"sorted":             {listing.Query{Sort: l.sort}, all, 6},
				"page":               {listing.Query{Sort: l.sort, Limit: 2, Offset: 2}, all[2:4], 6},
				"descending":         {listing.Query{Sort: "-" + l.sort, Limit: 1}, all[5:], 6},
				"last page":          {listing.Query{Sort: l.sort, Limit: 4, Offset: 4}, all[4:], 6},
				"past the end":       {listing.Query{Limit: 4, Offset: 8}, nil, 6},
				"search in any case": {listing.Query{Search: "FIT", Sort: l.sort, Limit: 1}, all[2:3], 2},
				"_ is a character":   {listing.Query{Search: "a_b", Limit: 5}, all[:1], 1},
				"% is a character":   {listing.Query{Search: "100%"}, all[4:5], 1},
				"nothing":            {listing.Query{Search: "nope", Limit: 5}, nil, 0},
			} {
				got, err := l.read(mine, tc.q)
				if err != nil || got.Items == nil || !slices.Equal(got.Items, tc.want) || got.Total != tc.total {
					t.Errorf("%s: %q of %d, %v; want %q of %d", what, got.Items, got.Total, err, tc.want, tc.total)
				}
			}
			var paged []string
			for offset := range all {
				page, err := l.read(mine, listing.Query{Limit: 1, Offset: offset})
				if err != nil {
					t.Fatal(err)
				}
				paged = append(paged, page.Items...)
			}
			if slices.Sort(paged); !slices.Equal(paged, all) {
				t.Errorf("rows of the same time, one by one: %q", paged)
			}
			if _, err := l.read(mine, listing.Query{Sort: "project_id; DROP TABLE runs"}); !errors.Is(err, listing.ErrSort) {
				t.Errorf("unknown sort: %v", err)
			}
		})
	}
}

// ListRowSuite holds what the rows of the lists carry beside their own
// columns, and the filters a page of the UI is built on.
func ListRowSuite(t *testing.T, repos *execstore.Repos) {
	ctx := context.Background()
	const p, other = "rows-a", "rows-b"
	at := time.Now().UTC().Truncate(time.Millisecond)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{p, other} {
		check(repos.Project.Create(ctx, id))
	}
	version := func(project, name string, n int, client string) *template.Template {
		v := &template.Template{ProjectID: project, Name: name, Version: n, YAML: "kind: Pipeline", ClientID: client, CreatedAt: at.Add(time.Duration(n) * time.Second)}
		check(repos.PipelineTemplate.Create(ctx, v))
		return v
	}
	var newest *template.Template
	for n := 1; n <= 60; n++ {
		newest = version(p, "many", n, "")
	}
	version(p, "one", 1, "")
	version(other, "many", 61, "")

	latest, err := repos.PipelineTemplate.List(ctx, p, template.Filter{Latest: true, Query: listing.Query{Sort: "name", Limit: 50}})
	check(err)
	if latest.Total != 2 || len(latest.Items) != 2 || latest.Items[0].Version != 60 || latest.Items[0].Versions != 60 || latest.Items[1].Versions != 1 {
		t.Fatalf("one row for each template: %+v of %d", latest.Items, latest.Total)
	}
	versions, err := repos.PipelineTemplate.List(ctx, p, template.Filter{Name: "many", Query: listing.Query{Sort: "-version", Limit: 10, Offset: 50}})
	check(err)
	if versions.Total != 60 || len(versions.Items) != 10 || versions.Items[9].Version != 1 {
		t.Errorf("the last versions: %+v of %d", versions.Items, versions.Total)
	}

	version(p, "one", 2, "an agent")
	byAgent := version(p, "one", 3, "an agent")
	person, err := repos.PipelineTemplate.LastByPerson(ctx, byAgent)
	check(err)
	if person != latest.Items[1].ID {
		t.Errorf("the last version of a person is %q, want %q", person, latest.Items[1].ID)
	}

	check(repos.Schedule.Create(ctx, &schedule.Schedule{ProjectID: p, ID: "rows-schedule", Name: "nightly", VersionID: newest.ID, ScheduleType: schedule.TypeCron, NextRunAt: at, CreatedAt: at, UpdatedAt: at}))
	schedules, err := repos.Schedule.List(ctx, p, listing.Query{})
	check(err)
	if s := schedules.Items[0]; s.TemplateName != "many" || s.TemplateVersion != 60 {
		t.Errorf("schedule row: %+v", s)
	}

	for _, r := range []run.Run{
		{ID: "rows-1", ScheduleID: "rows-schedule", PipelineName: "train", Status: run.StatusSuccess},
		{ID: "rows-2", PipelineName: "train", Status: run.StatusFailed},
		{ID: "rows-3", PipelineName: "report", Status: run.StatusFailed},
	} {
		r.ProjectID, r.PipelineYAML, r.StartedAt = p, "kind: Pipeline", at
		check(repos.Run.Create(ctx, &r))
	}
	runs, err := repos.Run.List(ctx, p, run.RunFilter{ScheduleID: "rows-schedule"})
	check(err)
	if runs.Total != 1 || runs.Items[0].ScheduleName != "nightly" {
		t.Errorf("runs of the schedule: %+v of %d", runs.Items, runs.Total)
	}
	for status, want := range map[string][]string{"": {"report", "train"}, run.StatusSuccess: {"train"}} {
		got, err := repos.Run.ListPipelines(ctx, p, "", status, listing.Query{})
		check(err)
		if n := listing.Map(got, func(s run.PipelineSummary) string { return s.Name }); !slices.Equal(n.Items, want) || got.Total != len(want) {
			t.Errorf("pipelines with a run of status %q: %q of %d", status, n.Items, got.Total)
		}
	}
	if one, err := repos.Run.ListPipelines(ctx, p, "train", "", listing.Query{Limit: 1}); err != nil || one.Total != 1 || one.Items[0].Name != "train" {
		t.Errorf("one pipeline: %+v, %v", one, err)
	}

	// What never ran comes after what ran last, on every database.
	ran := at.Add(-time.Hour)
	check(repos.Schedule.Create(ctx, &schedule.Schedule{ProjectID: p, ID: "rows-ran", Name: "ran", PipelineYAML: "kind: Pipeline", ScheduleType: schedule.TypeCron, NextRunAt: at, LastRunAt: &ran, CreatedAt: at, UpdatedAt: at}))
	for sort, want := range map[string]string{"last_run_at": "nightly", "-last_run_at": "ran"} {
		if got, err := repos.Schedule.List(ctx, p, listing.Query{Sort: sort}); err != nil || got.Items[0].Name != want {
			t.Errorf("schedules by %s: %+v, %v; want %s first", sort, got.Items, err, want)
		}
	}

	for _, v := range []notebook.NotebookVolume{{ID: "rows-free", Status: notebook.VolumeStatusReleased}, {ID: "rows-used", Status: notebook.VolumeStatusBound}} {
		v.ProjectID, v.Label, v.CreatedAt, v.UpdatedAt = p, v.ID, at, at
		check(repos.NotebookVolume.Create(ctx, &v))
	}
	volumes, err := repos.NotebookVolume.List(ctx, p, notebook.VolumeFilter{Status: notebook.VolumeStatusReleased, Query: listing.Query{Limit: 1}})
	check(err)
	if volumes.Total != 1 || volumes.Items[0].ID != "rows-free" {
		t.Errorf("released volumes: %+v of %d", volumes.Items, volumes.Total)
	}
	for _, name := range []string{"rows-free", "rows-used"} {
		check(repos.Notebook.Create(ctx, &notebook.NotebookServer{ProjectID: p, Name: "nb-" + name, VolumeID: name, Status: notebook.StatusRunning, CreatedAt: at, UpdatedAt: at}))
	}
	servers, err := repos.Notebook.List(ctx, p, notebook.ServerFilter{VolumeID: "rows-used"})
	check(err)
	if servers.Total != 1 || servers.Items[0].Name != "nb-rows-used" {
		t.Errorf("servers of the volume: %+v of %d", servers.Items, servers.Total)
	}
}
