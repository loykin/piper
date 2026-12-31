package controlplane

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/settings"
	"github.com/loykin/piper/internal/store"
)

type testProvider struct{}

func (testProvider) Authenticate(context.Context, *http.Request) (*security.Identity, error) {
	return &security.Identity{ID: "admin", SystemAdmin: true}, nil
}
func (testProvider) ListProjectRoles(context.Context, *security.Identity) (map[string]security.ProjectRole, error) {
	return nil, nil
}
func (testProvider) ProjectRole(context.Context, *security.Identity, string) (security.ProjectRole, error) {
	return security.ProjectRoleAdmin, nil
}
func (testProvider) AuthorizeSystem(context.Context, *security.Identity) error { return nil }

func TestConfigRejectsIncompleteAuthCapabilities(t *testing.T) {
	provider := testProvider{}
	for name, auth := range map[string]AuthConfig{
		"no explicit trusted mode":  {},
		"authenticator only":        {Authenticator: provider},
		"authorizer only":           {Authorizer: provider},
		"trusted with capabilities": {Trusted: true, Authenticator: provider, Authorizer: provider},
		"factory with capabilities": {Factory: func(AuthDependencies) (AuthConfig, error) { return AuthConfig{}, nil }, Authenticator: provider},
	} {
		if err := (Config{Auth: auth}).Validate(); err == nil {
			t.Errorf("%s: Validate succeeded", name)
		}
	}
}

func TestValidateControlDatabaseConfig(t *testing.T) {
	for name, db := range map[string]store.DBConfig{
		"postgres without dsn": {Driver: "postgres"},
		"postgres with path":   {Driver: "postgres", DSN: "postgres://x", Path: "x.db"},
		"sqlite with dsn":      {DSN: "postgres://x"},
		"unknown driver":       {Driver: "mysql"},
	} {
		if err := (Config{Auth: AuthConfig{Trusted: true}, DB: db}).Validate(); err == nil {
			t.Errorf("%s: Validate succeeded", name)
		}
	}
}

func TestAuthFactoryRunsDuringNew(t *testing.T) {
	provider := testProvider{}
	called := false
	a, err := New(Config{
		OutputDir: t.TempDir(),
		Auth: AuthConfig{Factory: func(deps AuthDependencies) (AuthConfig, error) {
			called = true
			if deps.DB == nil || deps.Driver != "sqlite" {
				t.Fatalf("factory dependencies = %+v", deps)
			}
			return AuthConfig{Authenticator: provider, Authorizer: provider}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	if !called {
		t.Fatal("auth factory was not called")
	}
	if a.cfg.Auth.Authenticator != provider || a.cfg.Auth.Factory != nil {
		t.Fatalf("auth after New = %+v", a.cfg.Auth)
	}
}

func TestDefaultOwner(t *testing.T) {
	remote := map[string]bool{"member-1": true}
	for _, tc := range []struct {
		hasLocal         bool
		requested, owner string
		wantErr          bool
	}{
		{true, "", project.LocalMemberID, false},
		{true, project.LocalMemberID, project.LocalMemberID, false},
		{true, "member-1", "member-1", false},
		{true, "member-2", "", true},
		{false, "", "", true},
		{false, project.LocalMemberID, "", true},
		{false, "member-1", "member-1", false},
	} {
		got, err := DefaultOwner(tc.hasLocal, remote)("p", tc.requested)
		if (err != nil) != tc.wantErr || got != tc.owner {
			t.Errorf("DefaultOwner(local=%v)(%q) = %q, %v", tc.hasLocal, tc.requested, got, err)
		}
	}
	if _, err := DefaultOwner(false, nil)("p", ""); err == nil || err.Error() != "owner_member_id is required: this Home has no Local Member" {
		t.Fatalf("empty owner without a Local Member: %v", err)
	}
}

type notAdmin struct{ testProvider }

func (notAdmin) Authenticate(context.Context, *http.Request) (*security.Identity, error) {
	return &security.Identity{ID: "user"}, nil
}
func (notAdmin) AuthorizeSystem(context.Context, *security.Identity) error {
	return &security.RefusedError{Reason: "not a system admin"}
}

// The Home tells its own settings to a system admin, and to nobody else.
func TestSettingsOfTheHome(t *testing.T) {
	var file settings.Sheet
	file.Add("Sign-In", settings.Flag("Sign-Up Disabled", true))
	for want, auth := range map[int]AuthConfig{
		http.StatusOK:        {Authenticator: testProvider{}, Authorizer: testProvider{}},
		http.StatusForbidden: {Authenticator: notAdmin{}, Authorizer: notAdmin{}},
	} {
		a, err := New(Config{OutputDir: t.TempDir(), Auth: auth, Settings: file})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = a.Close() })
		rec := httptest.NewRecorder()
		a.Handler(nil, Routing{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/system/settings", nil))
		body := rec.Body.String()
		if rec.Code != want {
			t.Errorf("%d: %s, want %d", rec.Code, body, want)
		}
		if want != http.StatusOK {
			continue
		}
		for _, part := range []string{"Sign-Up Disabled", settings.Database, settings.OldData, `"state":"healthy"`} {
			if !strings.Contains(body, part) {
				t.Errorf("no %s in %s", part, body)
			}
		}
	}
}
