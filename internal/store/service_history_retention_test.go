package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
)

func TestServingRepo_PurgeHistoryBefore(t *testing.T) {
	ctx := context.Background()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })

	const projectID = "service-history-retention-project"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}

	old := &serving.Service{ProjectID: projectID, Name: "old-svc", Status: "stopped", UpdatedAt: time.Now().UTC().Add(-48 * time.Hour)}
	recent := &serving.Service{ProjectID: projectID, Name: "recent-svc", Status: "stopped", UpdatedAt: time.Now().UTC()}
	if err := repos.Serving.AppendHistory(ctx, old); err != nil {
		t.Fatal(err)
	}
	if err := repos.Serving.AppendHistory(ctx, recent); err != nil {
		t.Fatal(err)
	}

	cutoff := time.Now().UTC().Add(-24 * time.Hour)
	removed, err := repos.Serving.PurgeHistoryBefore(ctx, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("expected 1 row removed, got %d", removed)
	}

	hist, err := repos.Serving.ListHistory(ctx, projectID, listing.Query{})
	if err != nil {
		t.Fatal(err)
	}
	if len(hist.Items) != 1 || hist.Items[0].Name != "recent-svc" {
		t.Fatalf("expected only recent-svc to survive, got %#v", hist)
	}
}
