package repotest

import (
	"context"
	"testing"
	"time"

	"github.com/loykin/piper/internal/experimentchart"
)

// ExperimentChartRepoSuite exercises experimentchart.Repository in an empty project.
func ExperimentChartRepoSuite(t *testing.T, repo experimentchart.Repository, projectID string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	save := func(from, revision string, want bool) {
		t.Helper()
		b := &experimentchart.Board{ProjectID: projectID, Experiment: "a / b", ChartsJSON: `["` + revision + `"]`, Revision: revision, UpdatedBy: "alice", UpdatedAt: now}
		if saved, err := repo.Save(ctx, from, b); err != nil || saved != want {
			t.Fatalf("Save(%q → %q) = %v, %v; want %v", from, revision, saved, err, want)
		}
	}
	if b, err := repo.Get(ctx, projectID, "a / b"); err != nil || b != nil {
		t.Fatalf("Get of none = %+v, %v", b, err)
	}
	save("gone", "r0", false)
	save("", "r1", true)
	save("", "r2", false) // two people arranged the first charts at once
	save("r1", "r3", true)
	save("r1", "r4", false)
	b, err := repo.Get(ctx, projectID, "a / b")
	if err != nil || b == nil || b.Revision != "r3" || b.ChartsJSON != `["r3"]` || b.UpdatedBy != "alice" || !b.UpdatedAt.Equal(now) {
		t.Fatalf("Get = %+v, %v", b, err)
	}
	if b, err := repo.Get(ctx, "other", "a / b"); err != nil || b != nil {
		t.Fatalf("Get in another project = %+v, %v", b, err)
	}
	if deleted, err := repo.Delete(ctx, "other", "a / b"); err != nil || deleted {
		t.Fatalf("Delete in another project = %v, %v", deleted, err)
	}
	save("r3", "r5", true)
	if deleted, err := repo.Delete(ctx, projectID, "a / b"); err != nil || !deleted {
		t.Fatalf("Delete = %v, %v", deleted, err)
	}
	save("r5", "r6", false)
	save("", "r7", true)
}
