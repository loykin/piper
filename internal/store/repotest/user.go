package repotest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/security"
)

// UserRepoSuite: a username belongs to one account, a second one gets
// security.ErrUsernameTaken (never a raw driver error), and a missing user
// is (nil, nil).
func UserRepoSuite(t *testing.T, users auth.UserRepository) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	name := "user-" + uuid.NewString()[:8]
	first := &auth.User{ID: uuid.NewString(), Username: name, PasswordHash: "hash", CreatedAt: now, UpdatedAt: now}
	if err := users.Create(ctx, first); err != nil {
		t.Fatal(err)
	}
	second := &auth.User{ID: uuid.NewString(), Username: name, PasswordHash: "hash", CreatedAt: now, UpdatedAt: now}
	if err := users.Create(ctx, second); !errors.Is(err, security.ErrUsernameTaken) {
		t.Fatalf("a second user named %s: err = %v, want ErrUsernameTaken", name, err)
	}
	if u, err := users.GetByUsername(ctx, name); err != nil || u == nil || u.ID != first.ID {
		t.Fatalf("GetByUsername = %+v, %v; want the first user", u, err)
	}
	if u, err := users.GetByUsername(ctx, "missing-"+name); u != nil || err != nil {
		t.Fatalf("GetByUsername of a missing user = %+v, %v; want nil, nil", u, err)
	}
	if u, err := users.GetByID(ctx, second.ID); u != nil || err != nil {
		t.Fatalf("GetByID of a missing user = %+v, %v; want nil, nil", u, err)
	}

	// Every field survives a create and an update, and the accounts that wait
	// for approval come first, however old.
	waiting := &auth.User{ID: uuid.NewString(), Username: "waiting-" + name, PasswordHash: "hash", Pending: true, MustChangePassword: true, CreatedAt: now.Add(-time.Hour), UpdatedAt: now}
	before, err := users.CountPending(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := users.Create(ctx, waiting); err != nil {
		t.Fatal(err)
	}
	if n, err := users.CountPending(ctx); err != nil || n != before+1 {
		t.Fatalf("CountPending = %d, %v; want %d", n, err, before+1)
	}
	list, err := users.List(ctx, security.PeopleFilter{Query: listing.Query{Limit: 1}})
	if err != nil || len(list.Items) != 1 || !list.Items[0].Pending || !list.Items[0].MustChangePassword {
		t.Fatalf("List starts with %+v, %v; want a pending account", list, err)
	}
	waiting.Pending, waiting.MustChangePassword, waiting.SystemAdmin, waiting.Disabled, waiting.PasswordHash = false, false, true, true, "new"
	if err := users.Update(ctx, waiting); err != nil {
		t.Fatal(err)
	}
	if u, err := users.GetByID(ctx, waiting.ID); err != nil || u.Pending || u.MustChangePassword || !u.SystemAdmin || !u.Disabled || u.PasswordHash != "new" {
		t.Fatalf("after Update = %+v, %v", u, err)
	}
}
