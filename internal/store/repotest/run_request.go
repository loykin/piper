package repotest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/runrequest"
)

// RunRequestRepoSuite exercises runrequest.Repository in an empty project.
func RunRequestRepoSuite(t *testing.T, repo runrequest.Repository, projectID string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	create := func(user, key, status string, at time.Time) (*runrequest.Request, error) {
		r := &runrequest.Request{ProjectID: projectID, ID: uuid.NewString(), TemplateVersionID: "t1", TemplateName: "fit", TemplateVersion: 2,
			RunsJSON: `[{"params":{}}]`, RunIDsJSON: "[]", Status: status, RequestedBy: user, IdempotencyKey: key, CreatedAt: at, UpdatedAt: at}
		return r, repo.Create(ctx, r)
	}
	first, err := create("alice", "k", runrequest.StatusAwaitingApproval, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := create("alice", "k", runrequest.StatusAwaitingApproval, now); !errors.Is(err, runrequest.ErrKeyReused) {
		t.Fatalf("same key = %v, want ErrKeyReused", err)
	}
	second, err := create("bob", "k", runrequest.StatusStarting, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("another requester's key: %v", err)
	}
	for range 2 { // no key never collides
		if _, err := create("alice", "", runrequest.StatusDenied, now.Add(-time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := repo.FindByKey(ctx, projectID, "alice", "k"); err != nil || got == nil || got.ID != first.ID || !got.CreatedAt.Equal(now) || got.DecidedAt != nil {
		t.Fatalf("FindByKey = %+v, %v", got, err)
	}
	if got, err := repo.Get(ctx, "other", first.ID); err != nil || got != nil {
		t.Fatalf("Get in another project = %+v, %v; want none", got, err)
	}
	if list, err := repo.List(ctx, projectID, listing.Query{Limit: 2}); err != nil || list.Total != 4 || len(list.Items) != 2 || list.Items[0].ID != second.ID || list.Items[1].ID != first.ID {
		t.Fatalf("List = %v, %v; want the newest two", list, err)
	}
	if n, err := repo.Count(ctx, projectID, runrequest.StatusAwaitingApproval); err != nil || n != 1 {
		t.Fatalf("waiting = %d, %v; want 1", n, err)
	}
	if list, err := repo.ListStarting(ctx); err != nil || len(list) != 1 || list[0].ID != second.ID {
		t.Fatalf("ListStarting = %v, %v", list, err)
	}
	first.Status, first.DecidedBy, first.DecidedAt, first.RunIDsJSON = runrequest.StatusStarted, "admin", &now, `["r1"]`
	for _, want := range []bool{true, false} { // the second decision finds it moved
		if moved, err := repo.Move(ctx, runrequest.StatusAwaitingApproval, first); err != nil || moved != want {
			t.Fatalf("Move = %v, %v; want %v", moved, err, want)
		}
	}
	if got, err := repo.Get(ctx, projectID, first.ID); err != nil || got.Status != runrequest.StatusStarted || got.DecidedBy != "admin" || got.RunIDsJSON != `["r1"]` {
		t.Fatalf("after Move = %+v, %v", got, err)
	}
}
