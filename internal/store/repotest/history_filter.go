package repotest

import (
	"context"
	"testing"
	"time"

	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/serving"
)

// HistoryFilterSuite checks the one filter both history lists take: the
// name filter is applied in the query (a case-insensitive substring), so
// the page and the count agree with it.
func HistoryFilterSuite(t *testing.T, notebooks notebook.Repository, services serving.Repository, projectID string) {
	t.Helper()
	ctx := context.Background()
	names := []string{"train-a", "Train-B", "serve-c"}
	for _, name := range names {
		if err := notebooks.Create(ctx, &notebook.NotebookServer{ProjectID: projectID, Name: name, Status: notebook.StatusRunning}); err != nil {
			t.Fatal(err)
		}
		if finished, err := notebooks.FinishRun(ctx, projectID, name, notebook.StatusStopped, ""); err != nil || !finished {
			t.Fatalf("FinishRun(%s) = %v, %v", name, finished, err)
		}
		if err := services.AppendHistory(ctx, &serving.Service{ProjectID: projectID, Name: name, Status: serving.StatusStopped, Endpoint: "http://" + name, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}

	// A service history entry keeps the endpoint the deployment served at.
	served, err := services.ListHistory(ctx, projectID, history.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range served {
		if h.Endpoint != "http://"+h.Name {
			t.Fatalf("service history %s endpoint = %q, want %q", h.Name, h.Endpoint, "http://"+h.Name)
		}
	}

	type lister struct {
		kind  string
		list  func(history.Filter) ([]string, error)
		count func(history.Filter) (int, error)
	}
	listers := []lister{
		{"notebook", func(f history.Filter) ([]string, error) {
			rows, err := notebooks.ListHistory(ctx, projectID, f)
			out := make([]string, 0, len(rows))
			for _, r := range rows {
				out = append(out, r.Name)
			}
			return out, err
		}, func(f history.Filter) (int, error) { return notebooks.CountHistory(ctx, projectID, f) }},
		{"service", func(f history.Filter) ([]string, error) {
			rows, err := services.ListHistory(ctx, projectID, f)
			out := make([]string, 0, len(rows))
			for _, r := range rows {
				out = append(out, r.Name)
			}
			return out, err
		}, func(f history.Filter) (int, error) { return services.CountHistory(ctx, projectID, f) }},
	}
	for _, l := range listers {
		all, err := l.list(history.Filter{})
		if err != nil || len(all) != 3 {
			t.Fatalf("%s: unfiltered = %v, %v; want 3 rows", l.kind, all, err)
		}
		matched, err := l.list(history.Filter{Name: "TRAIN"})
		if err != nil || len(matched) != 2 {
			t.Fatalf("%s: name TRAIN = %v, %v; want train-a and Train-B", l.kind, matched, err)
		}
		for _, name := range matched {
			if name == "serve-c" {
				t.Fatalf("%s: name TRAIN matched %q", l.kind, name)
			}
		}
		if n, err := l.count(history.Filter{Name: "train", Limit: 1}); err != nil || n != 2 {
			t.Fatalf("%s: count name train = %d, %v; want 2 (limit ignored)", l.kind, n, err)
		}
		page, err := l.list(history.Filter{Name: "train", Limit: 1, Offset: 1})
		if err != nil || len(page) != 1 || page[0] == "serve-c" {
			t.Fatalf("%s: second page of name train = %v, %v; want one train row", l.kind, page, err)
		}
		if none, err := l.list(history.Filter{Name: "nope"}); err != nil || len(none) != 0 {
			t.Fatalf("%s: name nope = %v, %v; want none", l.kind, none, err)
		}
	}
}
