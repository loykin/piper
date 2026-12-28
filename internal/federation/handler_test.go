package federation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/membertunnel"
	"github.com/loykin/piper/internal/project"
)

type handlerRepo struct {
	homeID string
	limit  int
}

func (*handlerRepo) SyncConfiguredMembers(context.Context, string, []string, time.Time) error {
	return nil
}
func (*handlerRepo) RecordMemberConnection(context.Context, string, string, bool, time.Time) error {
	return nil
}
func (*handlerRepo) CreateProject(context.Context, string, *project.Project, string) error {
	return nil
}
func (r *handlerRepo) members(homeID string) []*Member {
	return []*Member{
		{HomeID: homeID, ID: "member-a", Enabled: true},
		{HomeID: homeID, ID: "member-b", Enabled: true},
		{HomeID: homeID, ID: "member-local", Enabled: true},
	}
}

// ListMembers pages like the real repositories do in SQL.
func (r *handlerRepo) ListMembers(_ context.Context, homeID string, limit, offset int) ([]*Member, error) {
	r.homeID = homeID
	members := r.members(homeID)
	if limit > 0 {
		start := min(offset, len(members))
		members = members[start:min(start+limit, len(members))]
	}
	return members, nil
}

func (r *handlerRepo) CountMembers(_ context.Context, homeID string) (int, error) {
	return len(r.members(homeID)), nil
}
func (r *handlerRepo) ListAuditEvents(_ context.Context, homeID string, limit int) ([]*AuditEvent, error) {
	r.homeID = homeID
	r.limit = limit
	return []*AuditEvent{}, nil
}

func TestHandlerScopesDirectoryToHome(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &handlerRepo{}
	router := gin.New()
	NewHandler(repo, "home-a", nil, neverConnected).RegisterRoutes(router.Group("/api"))

	members := httptest.NewRecorder()
	router.ServeHTTP(members, httptest.NewRequest(http.MethodGet, "/api/federation/members", nil))
	if members.Code != http.StatusOK || repo.homeID != "home-a" {
		t.Fatalf("members status=%d home=%q body=%s", members.Code, repo.homeID, members.Body.String())
	}

	audit := httptest.NewRecorder()
	router.ServeHTTP(audit, httptest.NewRequest(http.MethodGet, "/api/federation/audit-events?limit=12", nil))
	if audit.Code != http.StatusOK || repo.limit != 12 {
		t.Fatalf("audit status=%d limit=%d body=%s", audit.Code, repo.limit, audit.Body.String())
	}
}

func neverConnected(string) membertunnel.Connection {
	return membertunnel.Connection{State: membertunnel.ConnectionNeverConnected}
}

// TestHandlerReportsConnectionState joins each directory entry with the
// connection state its owner reports, as flat fields of one entry.
func TestHandlerReportsConnectionState(t *testing.T) {
	gin.SetMode(gin.TestMode)
	connectedAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	disconnectedAt := connectedAt.Add(time.Hour)
	states := map[string]membertunnel.Connection{
		"member-a":     {State: membertunnel.ConnectionDisconnected, Runtime: "k8s", ConnectedAt: &connectedAt, DisconnectedAt: &disconnectedAt},
		"member-local": membertunnel.LocalConnection("baremetal"),
	}
	router := gin.New()
	NewHandler(&handlerRepo{}, "home-a", nil, func(memberID string) membertunnel.Connection {
		if state, ok := states[memberID]; ok {
			return state
		}
		return neverConnected(memberID)
	}).RegisterRoutes(router.Group("/api"))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/federation/members", nil))
	var got []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK || len(got) != 3 {
		t.Fatalf("status=%d err=%v body=%s", rec.Code, err, rec.Body.String())
	}
	want := []struct{ id, connection, runtime, connectedAt, disconnectedAt any }{
		{"member-a", "disconnected", "k8s", "2026-12-01T10:00:00Z", "2026-12-01T11:00:00Z"},
		{"member-b", "never_connected", "", nil, nil},
		{"member-local", "connected", "baremetal", nil, nil},
	}
	for i, w := range want {
		if got[i]["id"] != w.id || got[i]["connection"] != w.connection || got[i]["runtime"] != w.runtime || got[i]["connected_at"] != w.connectedAt || got[i]["disconnected_at"] != w.disconnectedAt || got[i]["enabled"] != true {
			t.Errorf("entry %d = %v, want %+v", i, got[i], w)
		}
	}
}

// TestHandlerPagesMembers passes limit/offset to the repository and reports
// its count.
func TestHandlerPagesMembers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewHandler(&handlerRepo{}, "home-a", nil, neverConnected).RegisterRoutes(router.Group("/api"))
	for _, tc := range []struct {
		query string
		ids   []string
	}{
		{"?limit=2", []string{"member-a", "member-b"}},
		{"?limit=2&offset=2", []string{"member-local"}},
		{"?limit=2&offset=9", []string{}},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/federation/members"+tc.query, nil))
		var got []struct{ ID string }
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Header().Get("X-Total-Count") != "3" {
			t.Fatalf("%s: total=%q err=%v body=%s", tc.query, rec.Header().Get("X-Total-Count"), err, rec.Body.String())
		}
		ids := []string{}
		for _, member := range got {
			ids = append(ids, member.ID)
		}
		if strings.Join(ids, ",") != strings.Join(tc.ids, ",") {
			t.Errorf("%s: ids=%v, want %v", tc.query, ids, tc.ids)
		}
	}
}

func TestHandlerRejectsInvalidAuditLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewHandler(&handlerRepo{}, "home-a", nil, neverConnected).RegisterRoutes(router.Group("/api"))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/federation/audit-events?limit=501", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}
