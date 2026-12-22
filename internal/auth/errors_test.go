package auth_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/security"
)

// TestAuthErrorsAnswerWhatTheyAre: a caller the provider refuses gets the
// refusal (401, 400, 409) with its reason; a failing store is a 500 that
// carries no SQL, on every route of the auth handlers, and keeps the refresh
// cookie so the browser can try again.
func TestAuthErrorsAnswerWhatTheyAre(t *testing.T) {
	gin.SetMode(gin.TestMode)
	f := newAgentFixture(t)
	alice := f.user(t, "alice", true, nil)
	router := gin.New()
	sessions := auth.NewHandler(f.provider, f.provider, false)
	users := auth.NewUserHandler(f.provider, f.provider)
	sessions.RegisterPublicRoutes(router.Group("/api"))
	signedIn := router.Group("/api", func(c *gin.Context) {
		c.Request = c.Request.WithContext(security.WithIdentity(c.Request.Context(), alice))
	})
	sessions.RegisterAuthenticatedRoutes(signedIn)
	users.RegisterRoutes(signedIn)

	do := func(method, path, body, refresh string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if refresh != "" {
			req.AddCookie(&http.Cookie{Name: security.RefreshCookie, Value: refresh})
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	expect := func(what string, rec *httptest.ResponseRecorder, status int, text string) {
		t.Helper()
		if rec.Code != status || !strings.Contains(rec.Body.String(), text) {
			t.Errorf("%s: status=%d body=%s, want %d with %q", what, rec.Code, rec.Body.String(), status, text)
		}
	}
	const login = `{"username":"alice","password":"password-alice"}`
	signIn := do(http.MethodPost, "/auth/login", login, "")
	expect("login", signIn, http.StatusOK, "alice")
	var refresh string
	for _, cookie := range signIn.Result().Cookies() {
		if cookie.Name == security.RefreshCookie {
			refresh = cookie.Value
		}
	}

	expect("wrong password", do(http.MethodPost, "/auth/login", `{"username":"alice","password":"wrong"}`, ""), http.StatusUnauthorized, "invalid credentials")
	expect("unknown user", do(http.MethodPost, "/auth/login", `{"username":"nobody","password":"wrong"}`, ""), http.StatusUnauthorized, "invalid credentials")
	refused := do(http.MethodPost, "/auth/refresh", "", "not-a-token")
	expect("invalid refresh token", refused, http.StatusUnauthorized, "invalid refresh token")
	if refused.Header().Get("Set-Cookie") == "" {
		t.Error("a refused refresh token was left in the browser")
	}
	expect("short password", do(http.MethodPost, "/users", `{"username":"bob","password":"short"}`, ""), http.StatusBadRequest, "at least 8 characters")
	expect("taken username", do(http.MethodPost, "/users", login, ""), http.StatusConflict, "username already in use")

	broken := func(what string, rec *httptest.ResponseRecorder) {
		t.Helper()
		expect(what, rec, http.StatusInternalServerError, "internal error (ref ")
		if body := rec.Body.String(); strings.Contains(body, "table") || strings.Contains(body, "session:") {
			t.Errorf("%s leaks the cause: %s", what, body)
		}
	}
	rename := func(from, to string) {
		t.Helper()
		if _, err := f.control.DB().Exec("ALTER TABLE " + from + " RENAME TO " + to); err != nil {
			t.Fatal(err)
		}
	}
	rename("auth_sessions", "auth_sessions_gone")
	broken("login without a session store", do(http.MethodPost, "/auth/login", login, ""))
	failed := do(http.MethodPost, "/auth/refresh", "", refresh)
	broken("refresh without a session store", failed)
	if cookie := failed.Header().Get("Set-Cookie"); cookie != "" {
		t.Errorf("a refresh that failed inside the server cleared the cookie: %s", cookie)
	}
	broken("logout without a session store", do(http.MethodPost, "/auth/logout", "", refresh))
	rename("auth_sessions_gone", "auth_sessions")
	rename("users", "users_gone")
	broken("login without a user store", do(http.MethodPost, "/auth/login", login, ""))
	broken("me without a user store", do(http.MethodGet, "/auth/me", "", ""))
	broken("create user without a user store", do(http.MethodPost, "/users", `{"username":"bob","password":"password-bob"}`, ""))
	rename("users_gone", "users")
	expect("refresh once the store is back", do(http.MethodPost, "/auth/refresh", "", refresh), http.StatusOK, "alice")
}
