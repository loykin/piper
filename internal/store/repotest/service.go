package repotest

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/store/execstore"
)

// ServiceSuite holds what a service is, from its deployments (serving.Repository).
func ServiceSuite(t *testing.T, repos *execstore.Repos) {
	t.Helper()
	ctx, repo := t.Context(), repos.Serving
	const a, b = "services-a", "services-b"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ids := func(deployments []*serving.Service) string {
		out := []string{}
		for _, d := range deployments {
			out = append(out, d.ID+":"+d.Status)
		}
		return fmt.Sprint(out)
	}
	add := func(project, id, olderWant string) *serving.Service {
		t.Helper()
		svc := &serving.Service{ProjectID: project, Name: "svc", ID: id, RunID: "run-" + id, Artifact: "fit/" + id, Status: serving.StatusStarting, YAML: "yaml " + id, CreatedBy: "dana"}
		older, err := repo.Add(ctx, svc)
		must(err)
		if got := ids(older); got != olderWant {
			t.Fatalf("older than %s = %s, want %s", id, got, olderWant)
		}
		return svc
	}
	// want compares the service by name and in the list, its deployments and its history.
	want := func(service, deployments string, history ...string) {
		t.Helper()
		got, err := repo.Get(ctx, a, "svc")
		must(err)
		list, err := repo.List(ctx, a, listing.Query{})
		must(err)
		rows, err := repo.Deployments(ctx, a, "svc")
		must(err)
		var one []*serving.Service
		if got != nil {
			one = append(one, got)
		}
		ended, err := repo.ListHistory(ctx, a, listing.Query{Sort: "ended_at"})
		must(err)
		past := []string{}
		for _, h := range ended.Items {
			past = append(past, h.RunID+":"+h.Status+":"+h.Reason)
		}
		if ids(one) != service || ids(list.Items) != service || ids(rows) != deployments || !slices.Equal(past, history) {
			t.Fatalf("service = %s, in the list %s, deployments = %s, history = %q\nwant %s, %s, %q", ids(one), ids(list.Items), ids(rows), past, service, deployments, history)
		}
	}
	for _, p := range []string{a, b} {
		must(repos.Project.Create(ctx, p))
		for _, id := range []string{"run-1", "run-2", "run-3", "run-4"} {
			ended := time.Now()
			must(repos.Run.Create(ctx, &run.Run{ProjectID: p, ID: id, Status: run.StatusRunning, StartedAt: ended}))
			if _, err := repos.Run.FinalizeStatusCAS(ctx, p, id, run.StatusFailed, &ended); err != nil {
				t.Fatal(err)
			}
		}
	}
	want("[]", "[]")

	add(b, "1", "[]") // the same name and id in another project
	one := add(a, "1", "[]")
	// The runtime may report before the address is recorded: neither loses the other.
	must(repo.SetStatus(ctx, one, serving.StatusRunning, ""))
	one.Endpoint, one.Namespace = "http://one", "ns"
	must(repo.SetRuntime(ctx, one))
	got, err := repo.Get(ctx, a, "svc")
	must(err)
	if got.Status != serving.StatusRunning || got.Endpoint != "http://one" || got.Namespace != "ns" || got.YAML != "yaml 1" ||
		got.Artifact != "fit/1" || got.CreatedBy != "dana" || got.CreatedAt.IsZero() {
		t.Fatalf("service = %+v", got)
	}

	// Which is the newest does not depend on the clock.
	two := add(a, "2", "[1:running]")
	if _, err := repos.DB().Exec("UPDATE service_deployments SET created_at=(SELECT created_at FROM projects WHERE id='" + a + "') WHERE id='2'"); err != nil {
		t.Fatal(err)
	}
	want("[1:running]", "[2:starting 1:running]")
	if model, err := repos.ServiceWithModel(ctx, a, "fit/1"); err != nil || model != "svc" {
		t.Fatalf("service with the model that answers = %q, %v", model, err)
	}
	if model, err := repos.ServiceWithModel(ctx, a, "fit/2"); err != nil || model != "svc" {
		t.Fatalf("service with the newest model = %q, %v", model, err)
	}
	must(repo.SetStatus(ctx, two, serving.StatusFailed, "boom"))
	want("[1:running]", "[2:failed 1:running]")
	// Each deployment holds its run; nothing else of the four is deployed.
	if n, err := repos.MarkDue(ctx, a, run.Due{Runs: time.Now().Add(time.Hour)}, 10); err != nil || n != 2 {
		t.Fatalf("marked %d runs, %v; want the two that no deployment has", n, err)
	}
	if _, err := repos.DB().Exec("UPDATE runs SET deletion=''"); err != nil {
		t.Fatal(err)
	}
	three := add(a, "3", "[2:failed 1:running]")
	must(repo.SetStatus(ctx, two, serving.StatusRunning, ""))
	want("[2:running]", "[3:starting 2:running 1:running]")
	must(repo.SetStatus(ctx, one, serving.StatusFailed, "exit 1"))
	time.Sleep(5 * time.Millisecond)

	// An end moves it to the history, once, with its own end when it had failed.
	must(repo.End(ctx, one, "replaced"))
	must(repo.End(ctx, one, "replaced"))
	want("[2:running]", "[3:starting 2:running]", "run-1:failed:exit 1")
	must(repo.End(ctx, two, "replaced"))
	want("[3:starting]", "[3:starting]", "run-1:failed:exit 1", "run-2:stopped:replaced")
	// The newest stays until there is a newer one.
	must(repo.End(ctx, three, ""))
	want("[3:stopped]", "[3:stopped]", "run-1:failed:exit 1", "run-2:stopped:replaced")
	rows, err := repo.Deployments(ctx, a, "svc")
	must(err)
	time.Sleep(5 * time.Millisecond)
	must(repo.End(ctx, three, "again"))
	add(a, "4", "[]")
	want("[4:starting]", "[4:starting]", "run-1:failed:exit 1", "run-2:stopped:replaced", "run-3:stopped:")
	ended, err := repo.ListHistory(ctx, a, listing.Query{Sort: "-ended_at", Limit: 1})
	must(err)
	if h := ended.Items[0]; !h.EndedAt.Equal(rows[0].UpdatedAt) || !h.StartedAt.Equal(rows[0].CreatedAt) || h.Artifact != "fit/3" || h.YAML != "yaml 3" {
		t.Fatalf("history = %+v, want the times of %+v", h, rows[0])
	}

	must(repo.Delete(ctx, a, "svc"))
	want("[]", "[]", "run-1:failed:exit 1", "run-2:stopped:replaced", "run-3:stopped:", "run-4:starting:")
	if other, err := repo.Get(ctx, b, "svc"); err != nil || other == nil || other.Status != serving.StatusStarting {
		t.Fatalf("the same name in another project = %+v, %v", other, err)
	}
}
