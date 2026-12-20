package auth_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/controlstore"
	"github.com/loykin/piper/internal/store/controlstore/sqlite"
)

type agentFixture struct {
	provider *auth.Provider
	control  *controlstore.Repos
	users    auth.UserRepository
}

// newAgentFixture is the built-in provider over an in-memory control
// database with projects p1 and p2.
func newAgentFixture(t *testing.T) *agentFixture {
	t.Helper()
	control, err := controlstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = control.Close() })
	for _, id := range []string{"p1", "p2"} {
		if err := control.Directory.Create(context.Background(), &project.Project{ID: id, Name: id, OwnerMemberID: project.LocalMemberID}); err != nil {
			t.Fatal(err)
		}
	}
	exec := control.Executor()
	users := sqlite.NewUserRepo(exec, store.PrimarySource)
	provider := auth.New(auth.Config{SigningKey: []byte("test-signing-key")}, users,
		sqlite.NewMemberRepo(exec, store.PrimarySource),
		sqlite.NewSessionRepo(exec, store.PrimarySource),
		sqlite.NewAgentTokenRepo(exec, store.PrimarySource))
	return &agentFixture{provider: provider, control: control, users: users}
}

// user creates a user, a member of each project in roles.
func (f *agentFixture) user(t *testing.T, name string, systemAdmin bool, roles map[string]security.ProjectRole) *security.Identity {
	t.Helper()
	ctx := context.Background()
	u, err := f.provider.CreateUser(ctx, security.CreateUserInput{Username: name, Password: "password-" + name, SystemAdmin: systemAdmin})
	if err != nil {
		t.Fatal(err)
	}
	for projectID, role := range roles {
		if err := f.provider.AddMember(ctx, &security.ProjectMember{ProjectID: projectID, UserID: u.ID, Role: role.String()}); err != nil {
			t.Fatal(err)
		}
	}
	return &security.Identity{ID: u.ID, Username: u.Username, SystemAdmin: systemAdmin}
}

func (f *agentFixture) authenticate(secret string) (*security.Identity, error) {
	req := httptest.NewRequest(http.MethodPost, "/api/projects/p1/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	return f.provider.AuthenticateAgent(context.Background(), req)
}

func (f *agentFixture) create(t *testing.T, holder *security.Identity, projectID string, role security.ProjectRole) (*security.AgentToken, string) {
	t.Helper()
	token, secret, err := f.provider.CreateAgentToken(context.Background(), holder, projectID, security.CreateAgentTokenInput{Name: "agent-" + role.String(), Role: role, ExpiresInDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	return token, secret
}

func TestAgentTokenCreateIsRoleBound(t *testing.T) {
	f := newAgentFixture(t)
	ctx := context.Background()
	viewer := f.user(t, "viewer", false, map[string]security.ProjectRole{"p1": security.ProjectRoleViewer})
	sysadmin := f.user(t, "root", true, nil)

	create := func(holder *security.Identity, name string, role security.ProjectRole, days int) error {
		_, _, err := f.provider.CreateAgentToken(ctx, holder, "p1", security.CreateAgentTokenInput{Name: name, Role: role, ExpiresInDays: days})
		return err
	}
	if err := create(viewer, "up", security.ProjectRoleMember, 30); !errors.Is(err, security.ErrAgentTokenForbidden) {
		t.Fatalf("viewer creating a member token: %v, want forbidden", err)
	}
	if err := create(sysadmin, "root", security.ProjectRoleViewer, 30); !errors.Is(err, security.ErrAgentTokenForbidden) || !strings.Contains(err.Error(), "member") {
		t.Fatalf("system admin without membership: %v, want forbidden naming membership", err)
	}
	for _, days := range []int{0, 366} {
		if err := create(viewer, "days", security.ProjectRoleViewer, days); !errors.Is(err, security.ErrAgentTokenInvalid) {
			t.Fatalf("expires_in_days %d: %v, want invalid", days, err)
		}
	}
	if err := create(viewer, "  ", security.ProjectRoleViewer, 30); !errors.Is(err, security.ErrAgentTokenInvalid) {
		t.Fatalf("blank name: %v, want invalid", err)
	}
	token, secret, err := f.provider.CreateAgentToken(ctx, viewer, "p1", security.CreateAgentTokenInput{Name: "reader", Role: security.ProjectRoleViewer, ExpiresInDays: 7})
	if err != nil {
		t.Fatalf("viewer creating a viewer token: %v", err)
	}
	if !strings.HasPrefix(secret, security.AgentTokenPrefix) || len(secret) != len(security.AgentTokenPrefix)+64 {
		t.Fatalf("secret %q: want %s + 64 hex characters", secret, security.AgentTokenPrefix)
	}
	if token.DisplayPrefix != secret[len(security.AgentTokenPrefix):len(security.AgentTokenPrefix)+8] {
		t.Fatalf("display prefix %q does not match the secret", token.DisplayPrefix)
	}
	if d := token.ExpiresAt.Sub(token.CreatedAt); d != 7*24*time.Hour {
		t.Fatalf("expiry = %v after creation, want 7 days", d)
	}
	if err := create(viewer, "reader", security.ProjectRoleViewer, 30); !errors.Is(err, security.ErrAgentTokenNameTaken) {
		t.Fatalf("repeated name: %v, want name taken", err)
	}
}

// A name is at most 128 characters, counted as characters, not bytes, and
// carries no control or text-direction characters.
func TestAgentTokenName(t *testing.T) {
	f := newAgentFixture(t)
	holder := f.user(t, "alice", false, map[string]security.ProjectRole{"p1": security.ProjectRoleMember})
	create := func(name string) error {
		_, _, err := f.provider.CreateAgentToken(context.Background(), holder, "p1", security.CreateAgentTokenInput{Name: name, Role: security.ProjectRoleViewer, ExpiresInDays: 30})
		return err
	}
	for _, name := range []string{strings.Repeat("가", 128), strings.Repeat("a", 128), "laptop 🚀", "<script>"} {
		if err := create(name); err != nil {
			t.Errorf("name %q (%d characters): %v", name, len([]rune(name)), err)
		}
	}
	for _, name := range []string{strings.Repeat("가", 129), strings.Repeat("a", 129), "tab\there", "nul\x00", "bell\a", "evil\u202Etxt.exe", "iso\u2066late", "mark\u200F"} {
		if err := create(name); !errors.Is(err, security.ErrAgentTokenInvalid) {
			t.Errorf("name %q: %v, want invalid", name, err)
		}
	}
}

func TestAgentTokenEffectiveRole(t *testing.T) {
	f := newAgentFixture(t)
	ctx := context.Background()
	admin := f.user(t, "admin", false, map[string]security.ProjectRole{"p1": security.ProjectRoleAdmin, "p2": security.ProjectRoleAdmin})
	adminToken, adminSecret := f.create(t, admin, "p1", security.ProjectRoleAdmin)
	_, memberSecret := f.create(t, admin, "p1", security.ProjectRoleMember)

	identity, err := f.authenticate(adminSecret)
	if err != nil {
		t.Fatal(err)
	}
	if identity.ID != admin.ID || identity.SystemAdmin || identity.ProjectScope == nil || identity.ProjectScope.ProjectID != "p1" || identity.ProjectScope.TokenID != adminToken.ID {
		t.Fatalf("identity = %+v, want the holder scoped to p1", identity)
	}
	if role, err := f.provider.ProjectRole(ctx, identity, "p1"); err != nil || role != security.ProjectRoleAdmin {
		t.Fatalf("admin token role = %v, %v", role, err)
	}
	if _, err := f.provider.ProjectRole(ctx, identity, "p2"); err == nil {
		t.Fatal("a p1 token has a role in p2")
	}
	if roles, err := f.provider.ListProjectRoles(ctx, identity); err != nil || len(roles) != 1 || roles["p1"] != security.ProjectRoleAdmin {
		t.Fatalf("ListProjectRoles = %v, %v; want only p1", roles, err)
	}
	if err := f.provider.AuthorizeSystem(ctx, identity); err == nil {
		t.Fatal("an agent token identity passed AuthorizeSystem")
	}

	memberIdentity, err := f.authenticate(memberSecret)
	if err != nil {
		t.Fatal(err)
	}
	if role, err := f.provider.ProjectRole(ctx, memberIdentity, "p1"); err != nil || role != security.ProjectRoleMember {
		t.Fatalf("member token held by an admin = %v, %v; want member", role, err)
	}

	// Demoting the holder lowers every token's role at its next use.
	if err := f.provider.UpdateMember(ctx, &security.ProjectMember{ProjectID: "p1", UserID: admin.ID, Role: "viewer"}); err != nil {
		t.Fatal(err)
	}
	if role, err := f.provider.ProjectRole(ctx, identity, "p1"); err != nil || role != security.ProjectRoleViewer {
		t.Fatalf("admin token after demotion = %v, %v; want viewer", role, err)
	}
	// Removing the holder ends the role at once and deletes the tokens.
	if err := f.provider.RemoveMember(ctx, "p1", admin.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.provider.ProjectRole(ctx, identity, "p1"); err == nil {
		t.Fatal("a removed member's token still has a role")
	}
	if _, err := f.authenticate(adminSecret); err == nil {
		t.Fatal("a removed member's token still authenticates")
	}
}

func TestAgentTokenRejected(t *testing.T) {
	f := newAgentFixture(t)
	ctx := context.Background()
	holder := f.user(t, "holder", false, map[string]security.ProjectRole{"p1": security.ProjectRoleMember})

	if _, err := f.authenticate(security.AgentTokenPrefix + strings.Repeat("0", 64)); err == nil {
		t.Fatal("an unknown token authenticated")
	}
	if _, err := f.authenticate("not-an-agent-token"); err == nil {
		t.Fatal("a malformed token authenticated")
	}

	token, secret := f.create(t, holder, "p1", security.ProjectRoleViewer)
	if _, err := f.authenticate(secret); err != nil {
		t.Fatalf("a valid token: %v", err)
	}
	if got, _ := f.provider.GetAgentToken(ctx, "p1", token.ID); got == nil || got.LastUsedAt == nil {
		t.Fatalf("last_used_at after use = %+v", got)
	}

	// Expired.
	if _, err := f.control.DB().Exec(`UPDATE agent_tokens SET expires_at=? WHERE id=?`, time.Now().UTC().Add(-time.Minute), token.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.authenticate(secret); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("an expired token: %v, want expired", err)
	}
	if _, err := f.control.DB().Exec(`UPDATE agent_tokens SET expires_at=? WHERE id=?`, time.Now().UTC().Add(time.Hour), token.ID); err != nil {
		t.Fatal(err)
	}

	// Disabled holder.
	u, err := f.users.GetByID(ctx, holder.ID)
	if err != nil {
		t.Fatal(err)
	}
	u.Disabled = true
	if err := f.users.Update(ctx, u); err != nil {
		t.Fatal(err)
	}
	if _, err := f.authenticate(secret); err == nil {
		t.Fatal("a disabled user's token authenticated")
	}
	u.Disabled = false
	if err := f.users.Update(ctx, u); err != nil {
		t.Fatal(err)
	}
	if _, err := f.authenticate(secret); err != nil {
		t.Fatalf("token after re-enabling: %v", err)
	}

	// Revoked.
	if err := f.provider.DeleteAgentToken(ctx, "p1", token.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.authenticate(secret); err == nil {
		t.Fatal("a revoked token authenticated")
	}
}
