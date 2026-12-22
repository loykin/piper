package execplane

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/security"
)

// TestStoreFailureIsNotARefusal: over the whole security boundary of a Home
// with built-in auth, 401 and 403 are answers about the caller. A store that
// fails while the caller is authenticated, their role is read or a member is
// added is a 500 that carries no cause, and lets nobody in.
func TestStoreFailureIsNotARefusal(t *testing.T) {
	home := newAgentHome(t)
	aliceID, alice := agentUser(t, home.provider, "alice", false, map[string]security.ProjectRole{"p1": security.ProjectRoleAdmin})
	_, bob := agentUser(t, home.provider, "bob", false, nil)
	_, root := agentUser(t, home.provider, "root", true, nil)
	token := createAgentToken(t, home.engine, "p1", alice, "agent", security.ProjectRoleViewer).Secret

	get := func(path, bearer string) *httptest.ResponseRecorder {
		return serveBearer(home.engine, http.MethodGet, path, bearer, "", nil)
	}
	mcp := func(bearer string) *httptest.ResponseRecorder {
		_, rec := mcpInitialize(t, home.engine, "p1", bearer, "2025-11-25")
		return rec
	}
	add := func(body string) *httptest.ResponseRecorder {
		return serveBearer(home.engine, http.MethodPost, "/api/projects/p1/members", alice, body, nil)
	}
	expect := func(what string, rec *httptest.ResponseRecorder, status int, text string) {
		t.Helper()
		if rec.Code != status || !strings.Contains(rec.Body.String(), text) {
			t.Errorf("%s: status=%d body=%s, want %d with %q", what, rec.Code, rec.Body.String(), status, text)
		}
	}
	failing := func(table string, checks func(broken func(string, *httptest.ResponseRecorder))) {
		t.Helper()
		rename := func(from, to string) {
			if _, err := home.db.Exec("ALTER TABLE " + from + " RENAME TO " + to); err != nil {
				t.Fatal(err)
			}
		}
		rename(table, table+"_gone")
		checks(func(what string, rec *httptest.ResponseRecorder) {
			t.Helper()
			expect(what+" without "+table, rec, http.StatusInternalServerError, "(ref ")
			if strings.Contains(rec.Body.String(), "table") {
				t.Errorf("%s without %s leaks the cause: %s", what, table, rec.Body.String())
			}
		})
		rename(table+"_gone", table)
	}

	expect("bad session", get("/api/projects", "not-a-token"), http.StatusUnauthorized, "invalid access token")
	expect("bad agent token", mcp(security.AgentTokenPrefix+"nope"), http.StatusUnauthorized, "invalid agent token")
	expect("no membership", get("/api/projects/p1/runs", bob), http.StatusForbidden, "no access to project")
	expect("not a system admin", get("/api/system/users", alice), http.StatusForbidden, "system admin required")
	expect("unknown username", add(`{"username":"nobody","role":"viewer"}`), http.StatusBadRequest, "user not found")
	expect("unknown user id", add(`{"user_id":"nobody","role":"viewer"}`), http.StatusBadRequest, "user not found")
	expect("already a member", add(`{"username":"alice","role":"viewer"}`), http.StatusConflict, "already a member")
	expect("already a member by id", add(`{"user_id":"`+aliceID+`","role":"viewer"}`), http.StatusConflict, "already a member")

	failing("users", func(broken func(string, *httptest.ResponseRecorder)) {
		broken("me", get("/api/auth/me", alice))
		broken("project list", get("/api/projects", alice))
		broken("project route", get("/api/projects/p1/runs", alice))
		broken("system route", get("/api/system/users", root))
		broken("agent token", mcp(token))
	})
	failing("agent_tokens", func(broken func(string, *httptest.ResponseRecorder)) {
		broken("agent token", mcp(token))
	})
	failing("project_members", func(broken func(string, *httptest.ResponseRecorder)) {
		broken("project list", get("/api/projects", alice))
		broken("relayed project route", get("/api/projects/p1/runs", alice))
		broken("Home project route", get("/api/projects/p1/members", alice))
		broken("agent token", mcp(token))
	})
	// The role check reads project_members too, so a failing insert is made
	// with a trigger.
	if _, err := home.db.Exec(`CREATE TRIGGER refuse_members BEFORE INSERT ON project_members BEGIN SELECT RAISE(ABORT, 'disk table full'); END`); err != nil {
		t.Fatal(err)
	}
	rec := add(`{"username":"bob","role":"viewer"}`)
	expect("add member with a failing store", rec, http.StatusInternalServerError, "(ref ")
	if strings.Contains(rec.Body.String(), "disk") {
		t.Errorf("add member leaks the cause: %s", rec.Body.String())
	}
	if _, err := home.db.Exec(`DROP TRIGGER refuse_members`); err != nil {
		t.Fatal(err)
	}
	expect("add member once the store is back", add(`{"username":"bob","role":"viewer"}`), http.StatusCreated, "bob")
}
