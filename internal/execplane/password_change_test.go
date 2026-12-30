package execplane

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/security"
)

// TestATemporaryPasswordOpensNothing: a user whose password somebody else
// chose reaches only /api/auth, on every kind of control route, until it is
// changed.
func TestATemporaryPasswordOpensNothing(t *testing.T) {
	home := newAgentHome(t)
	ctx := context.Background()
	created, err := home.provider.CreateUser(ctx, security.CreateUserInput{
		Username: "dana", Password: "password-temp", SystemAdmin: true, MustChangePassword: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	session, err := home.provider.Login(ctx, created.Username, "password-temp")
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{"/api/projects", "/api/projects/p1/runs", "/api/projects/p1/members", "/api/system/users"}
	for _, path := range paths {
		rec := serveBearer(home.engine, http.MethodGet, path, session.AccessToken, "", nil)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"password_change_required"`) {
			t.Errorf("%s with a temporary password: %d %s", path, rec.Code, rec.Body)
		}
	}
	if rec := serveBearer(home.engine, http.MethodGet, "/api/auth/me", session.AccessToken, "", nil); rec.Code != http.StatusOK {
		t.Fatalf("me: %d %s", rec.Code, rec.Body)
	}
	if rec := serveBearer(home.engine, http.MethodPost, "/api/auth/password", session.AccessToken,
		`{"current_password":"password-temp","new_password":"password-own"}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("change: %d %s", rec.Code, rec.Body)
	}
	for _, path := range paths {
		if rec := serveBearer(home.engine, http.MethodGet, path, session.AccessToken, "", nil); rec.Code != http.StatusOK {
			t.Errorf("%s after the change: %d %s", path, rec.Code, rec.Body)
		}
	}
}
