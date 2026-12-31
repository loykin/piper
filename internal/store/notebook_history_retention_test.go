package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
)

func TestNotebookRepo_PurgeHistoryBefore(t *testing.T) {
	ctx := context.Background()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })

	const projectID = "notebook-history-retention-project"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}

	recordNotebookRun(t, repos, projectID, "old-nb")
	recordNotebookRun(t, repos, projectID, "recent-nb")

	// FinishRun always stamps stopped_at with time.Now(); backdate the
	// "old" row directly so the TTL cutoff actually has something to catch.
	backdated := time.Now().UTC().Add(-48 * time.Hour)
	if _, err := repos.DB().ExecContext(ctx, `UPDATE notebook_history SET stopped_at = ? WHERE name = ?`, backdated, "old-nb"); err != nil {
		t.Fatal(err)
	}

	cutoff := time.Now().UTC().Add(-24 * time.Hour)
	removed, err := repos.Notebook.PurgeHistoryBefore(ctx, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("expected 1 row removed, got %d", removed)
	}

	hist, err := repos.Notebook.ListHistory(ctx, projectID, listing.Query{})
	if err != nil {
		t.Fatal(err)
	}
	if len(hist.Items) != 1 || hist.Items[0].Name != "recent-nb" {
		t.Fatalf("expected only recent-nb to survive, got %#v", hist)
	}
}
