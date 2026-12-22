package repotest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/auth"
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
}
