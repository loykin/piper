package repotest

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// AgentTokenRepoSuite runs over the control plane: an agent token belongs to
// one membership (project_id, user_id) and goes with it, whether the
// membership, the user or the project is deleted; lookups are scoped to the
// URL's project; a name is unique per holder and project; last_used_at moves
// only when stale.
func AgentTokenRepoSuite(t *testing.T, directory project.Repository, users auth.UserRepository, members security.ProjectMemberRepository, tokens auth.AgentTokenRepository) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	suffix := uuid.NewString()[:8]
	projectA, projectB := "tokens-a-"+suffix, "tokens-b-"+suffix
	for _, id := range []string{projectA, projectB} {
		if err := directory.Create(ctx, &project.Project{ID: id, Name: id, OwnerMemberID: project.LocalMemberID}); err != nil {
			t.Fatalf("create project %s: %v", id, err)
		}
	}
	newUser := func(name string) string {
		u := &auth.User{ID: uuid.NewString(), Username: name + "-" + suffix, PasswordHash: "hash", CreatedAt: now, UpdatedAt: now}
		if err := users.Create(ctx, u); err != nil {
			t.Fatalf("create user %s: %v", name, err)
		}
		return u.ID
	}
	alice, bob := newUser("alice"), newUser("bob")
	for _, m := range []struct{ project, user string }{{projectA, alice}, {projectA, bob}, {projectB, alice}} {
		if err := members.Add(ctx, &security.ProjectMember{ProjectID: m.project, UserID: m.user, Role: "member", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatalf("add member: %v", err)
		}
	}
	if err := members.Add(ctx, &security.ProjectMember{ProjectID: projectA, UserID: alice, Role: "viewer", CreatedAt: now, UpdatedAt: now}); !errors.Is(err, security.ErrMemberExists) {
		t.Errorf("adding a member again: %v, want ErrMemberExists", err)
	}
	if got, err := members.ListByUser(ctx, alice); err != nil || len(got) != 2 {
		t.Errorf("projects of a user = %v, %v; want 2", got, err)
	}
	if got, err := members.ListByProject(ctx, projectA, security.PeopleFilter{}); err != nil || len(got.Items) != 2 || got.Items[0].UserID > got.Items[1].UserID {
		t.Errorf("members = %+v, %v; want 2 by user id", got.Items, err)
	}
	if got, err := members.ListByProject(ctx, projectA, security.PeopleFilter{IDs: []string{bob}}); err != nil || len(got.Items) != 1 || got.Items[0].UserID != bob {
		t.Errorf("members with an id = %+v, %v; want that one", got.Items, err)
	}
	create := func(projectID, userID, name string, created time.Time) *auth.AgentToken {
		t.Helper()
		token := &auth.AgentToken{ID: uuid.NewString(), ProjectID: projectID, UserID: userID, Name: name, Role: "viewer",
			TokenHash: uuid.NewString(), DisplayPrefix: "abcd1234", CreatedAt: created, ExpiresAt: created.Add(24 * time.Hour)}
		if err := tokens.Create(ctx, token); err != nil {
			t.Fatalf("create token %s: %v", name, err)
		}
		return token
	}
	first := create(projectA, alice, "laptop", now)
	second := create(projectA, alice, "ci", now.Add(time.Second))
	bobs := create(projectA, bob, "laptop", now.Add(2*time.Second))
	other := create(projectB, alice, "laptop", now)

	dup := *first
	dup.ID, dup.TokenHash = uuid.NewString(), uuid.NewString()
	if err := tokens.Create(ctx, &dup); !errors.Is(err, security.ErrAgentTokenNameTaken) {
		t.Fatalf("a second token with the same holder, project and name: err = %v, want ErrAgentTokenNameTaken", err)
	}
	// Concurrent creates of one name: exactly one wins, every other
	// answers ErrAgentTokenNameTaken (never a raw driver error).
	const racers = 8
	errs := make(chan error, racers)
	var wg sync.WaitGroup
	for range racers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- tokens.Create(ctx, &auth.AgentToken{ID: uuid.NewString(), ProjectID: projectB, UserID: alice, Name: "race", Role: "viewer",
				TokenHash: uuid.NewString(), DisplayPrefix: "race0000", CreatedAt: now, ExpiresAt: now.Add(time.Hour)})
		}()
	}
	wg.Wait()
	close(errs)
	created := 0
	for err := range errs {
		switch {
		case err == nil:
			created++
		case !errors.Is(err, security.ErrAgentTokenNameTaken):
			t.Fatalf("concurrent create of one name: err = %v, want nil or ErrAgentTokenNameTaken", err)
		}
	}
	if created != 1 {
		t.Fatalf("concurrent creates of one name created %d tokens, want 1", created)
	}
	if err := tokens.Create(ctx, &auth.AgentToken{ID: uuid.NewString(), ProjectID: projectB, UserID: bob, Name: "x", Role: "viewer",
		TokenHash: uuid.NewString(), DisplayPrefix: "x", CreatedAt: now, ExpiresAt: now}); err == nil {
		t.Fatal("a token was created without a membership")
	}

	if got, err := tokens.GetByHash(ctx, first.TokenHash); err != nil || got == nil || got.ID != first.ID || got.ProjectID != projectA || got.LastUsedAt != nil {
		t.Fatalf("GetByHash = %+v, %v", got, err)
	}
	if got, err := tokens.GetByHash(ctx, "unknown"); err != nil || got != nil {
		t.Fatalf("GetByHash unknown = %+v, %v; want nil, nil", got, err)
	}
	if got, err := tokens.Get(ctx, projectB, first.ID); err != nil || got != nil {
		t.Fatalf("Get from another project = %+v, %v; want nil, nil", got, err)
	}
	ids := func(list []*auth.AgentToken) []string {
		out := make([]string, len(list))
		for i, token := range list {
			out[i] = token.ID
		}
		return out
	}
	if list, err := tokens.List(ctx, projectA, ""); err != nil || !equalStrings(ids(list), []string{bobs.ID, second.ID, first.ID}) {
		t.Fatalf("List project = %v, %v; want newest first", ids(list), err)
	}
	if list, err := tokens.List(ctx, projectA, alice); err != nil || !equalStrings(ids(list), []string{second.ID, first.ID}) {
		t.Fatalf("List holder = %v, %v", ids(list), err)
	}
	if list, err := tokens.List(ctx, "no-such-project", ""); err != nil || list == nil || len(list) != 0 {
		t.Fatalf("List empty = %#v, %v; want []", list, err)
	}

	used := now.Add(time.Hour)
	if err := tokens.TouchLastUsed(ctx, first.ID, used, used.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := tokens.TouchLastUsed(ctx, first.ID, used.Add(30*time.Second), used.Add(-30*time.Second)); err != nil {
		t.Fatal(err)
	}
	if got, _ := tokens.Get(ctx, projectA, first.ID); got == nil || got.LastUsedAt == nil || !got.LastUsedAt.Equal(used) {
		t.Fatalf("last_used_at after a fresh touch = %+v; want %v (the second touch is within the interval)", got, used)
	}
	if err := tokens.TouchLastUsed(ctx, first.ID, used.Add(2*time.Minute), used.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got, _ := tokens.Get(ctx, projectA, first.ID); got == nil || got.LastUsedAt == nil || !got.LastUsedAt.Equal(used.Add(2*time.Minute)) {
		t.Fatalf("last_used_at after a stale touch = %+v", got)
	}

	if err := tokens.Delete(ctx, projectB, first.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := tokens.Get(ctx, projectA, first.ID); got == nil {
		t.Fatal("Delete with another project's id removed the token")
	}
	if err := tokens.Delete(ctx, projectA, first.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := tokens.Get(ctx, projectA, first.ID); err != nil || got != nil {
		t.Fatalf("token after Delete = %+v, %v", got, err)
	}

	// Membership removal, user delete and project delete cascade.
	if err := members.Remove(ctx, projectA, bob); err != nil {
		t.Fatal(err)
	}
	if got, err := tokens.Get(ctx, projectA, bobs.ID); err != nil || got != nil {
		t.Fatalf("token after its membership was removed = %+v, %v", got, err)
	}
	if err := directory.Delete(ctx, projectB); err != nil {
		t.Fatal(err)
	}
	if got, err := tokens.Get(ctx, projectB, other.ID); err != nil || got != nil {
		t.Fatalf("token after its project was deleted = %+v, %v", got, err)
	}
	if err := users.Delete(ctx, alice); err != nil {
		t.Fatal(err)
	}
	if got, err := tokens.Get(ctx, projectA, second.ID); err != nil || got != nil {
		t.Fatalf("token after its user was deleted = %+v, %v", got, err)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
