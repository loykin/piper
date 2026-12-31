package repotest

import (
	"context"
	"errors"
	"testing"

	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/tensorboard"
)

// TensorBoardRepoSuite exercises tensorboard.Repository.
func TensorBoardRepoSuite(t *testing.T, projects project.ExecutionRepository, runs run.Repository, repo tensorboard.Repository) {
	t.Helper()
	ctx := context.Background()
	const a, b = "tensorboard-a", "tensorboard-b"
	for _, id := range []string{a, b} {
		if err := projects.Create(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err := runs.Create(ctx, &run.Run{ID: "run-1", ProjectID: id, PipelineName: "p", Status: run.StatusSuccess}); err != nil {
			t.Fatal(err)
		}
	}
	create := func(projectID, name string) error {
		return repo.Create(ctx, &tensorboard.TensorBoard{ProjectID: projectID, Name: name, RunID: "run-1", Artifact: "train/logs",
			Status: tensorboard.StatusStarting, YAML: "kind: TensorBoard", CreatedBy: "alice"})
	}
	for _, key := range [][2]string{{a, "one"}, {a, "two"}, {b, "one"}} {
		if err := create(key[0], key[1]); err != nil {
			t.Fatalf("create %v: %v", key, err)
		}
	}
	if err := create(a, "one"); !errors.Is(err, tensorboard.ErrExists) {
		t.Fatalf("a name in use: %v, want ErrExists", err)
	}

	// The runtime may report before the placement is recorded: neither loses the other.
	if err := repo.SetStatus(ctx, a, "one", tensorboard.StatusFailed, "boom", ""); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetPlacement(ctx, a, "one", folderserver.Placement{Endpoint: "http://h:1", Namespace: "ns"}); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get(ctx, a, "one")
	if err != nil || got == nil || got.Status != tensorboard.StatusFailed || got.Reason != "boom" || got.Endpoint != "http://h:1" ||
		got.Namespace != "ns" || got.RunID != "run-1" || got.Artifact != "train/logs" || got.YAML != "kind: TensorBoard" || got.CreatedBy != "alice" ||
		got.CreatedAt.IsZero() {
		t.Fatalf("after a report and its placement: %+v, %v", got, err)
	}
	for _, endpoint := range []string{"", "http://h:2"} {
		if err := repo.SetStatus(ctx, a, "one", tensorboard.StatusRunning, "", endpoint); err != nil {
			t.Fatal(err)
		}
		want := endpoint
		if want == "" {
			want = "http://h:1" // kept
		}
		if got, err := repo.Get(ctx, a, "one"); err != nil || got.Endpoint != want || got.Reason != "" {
			t.Fatalf("status with endpoint %q: %+v, %v", endpoint, got, err)
		}
	}
	if other, err := repo.Get(ctx, b, "one"); err != nil || other.Status != tensorboard.StatusStarting {
		t.Fatalf("the same name in another project changed: %+v, %v", other, err)
	}

	if page, err := repo.List(ctx, a, listing.Query{Limit: 1, Offset: 1}); err != nil || len(page.Items) != 1 {
		t.Fatalf("second page: %d rows, %v", page.Total, err)
	}
	if err := repo.Delete(ctx, a, "one"); err != nil {
		t.Fatal(err)
	}
	if gone, err := repo.Get(ctx, a, "one"); err != nil || gone != nil {
		t.Fatalf("after delete: %+v, %v", gone, err)
	}
	for id, want := range map[string]int{a: 1, b: 1} {
		all, err := repo.List(ctx, id, listing.Query{})
		if err != nil || len(all.Items) != want {
			t.Fatalf("%s: %d rows, %v", id, len(all.Items), err)
		}
	}
}
