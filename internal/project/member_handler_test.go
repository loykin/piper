package project

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/security"
)

type memberManagerStub struct {
	members []*security.ProjectMember
}

type userDirectoryStub struct {
	users []*security.User
}

func (s *userDirectoryStub) GetUser(_ context.Context, userID string) (*security.User, error) {
	for _, user := range s.users {
		if user.ID == userID {
			return user, nil
		}
	}
	return nil, nil
}

func (s *userDirectoryStub) ListUsers(context.Context, security.PeopleFilter) (listing.Page[*security.User], error) {
	return listing.All(s.users), nil
}

func (s *userDirectoryStub) CountUsers(context.Context) (int, error) {
	return len(s.users), nil
}

func (s *memberManagerStub) ListMembers(context.Context, string, security.PeopleFilter) (listing.Page[*security.ProjectMember], error) {
	return listing.All(s.members), nil
}
func (s *memberManagerStub) AddMember(context.Context, *security.ProjectMember) error {
	return nil
}
func (s *memberManagerStub) GetMember(context.Context, string, string) (*security.ProjectMember, error) {
	return nil, nil
}
func (s *memberManagerStub) UpdateMember(context.Context, *security.ProjectMember) error {
	return nil
}
func (s *memberManagerStub) RemoveMember(context.Context, string, string) error {
	return nil
}

func TestMemberHandlerUsesProjectContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	manager := &memberManagerStub{members: []*security.ProjectMember{
		{ProjectID: "project-a", UserID: "user-a", Role: "admin"},
	}}
	group := router.Group("/projects/:project_id", func(c *gin.Context) {
		ctx := WithContext(c.Request.Context(), Context{
			ID:   c.Param("project_id"),
			Role: security.ProjectRoleAdmin,
		})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	NewMemberHandler(manager).RegisterRoutes(group)

	req := httptest.NewRequest(http.MethodGet, "/projects/project-a/members", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

func TestMemberCandidatesUseUsernamesAndExcludeExistingOrDisabledUsers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	manager := &memberManagerStub{members: []*security.ProjectMember{
		{ProjectID: "project-a", UserID: "existing-id", Role: "member"},
	}}
	users := &userDirectoryStub{users: []*security.User{
		{ID: "available-id", Username: "available-user"},
		{ID: "existing-id", Username: "existing-user"},
		{ID: "disabled-id", Username: "disabled-user", Disabled: true},
		{ID: "admin-id", Username: "system-admin", SystemAdmin: true},
	}}
	group := router.Group("/projects/:project_id", func(c *gin.Context) {
		ctx := WithContext(c.Request.Context(), Context{
			ID:   c.Param("project_id"),
			Role: security.ProjectRoleAdmin,
		})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	NewMemberHandler(manager, users).RegisterRoutes(group)

	req := httptest.NewRequest(http.MethodGet, "/projects/project-a/members/candidates", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	// A system admin is an account like any other here: membership is what
	// gives them agent tokens and a place in the member list.
	if len(got) != 2 || got[0]["username"] != "available-user" || got[1]["username"] != "system-admin" {
		t.Fatalf("candidates = %#v, want available-user and system-admin", got)
	}
	if _, found := got[0]["user_id"]; found {
		t.Fatalf("candidate exposed internal user_id: %#v", got[0])
	}
}

// TestMemberHandlerRejectsUnknownRole: add and update answer 400 for a
// role that is not viewer, member or admin, before anything is written.
func TestMemberHandlerRejectsUnknownRole(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/projects/:project_id", func(c *gin.Context) {
		c.Request = c.Request.WithContext(WithContext(c.Request.Context(), Context{ID: c.Param("project_id"), Role: security.ProjectRoleAdmin}))
		c.Next()
	})
	NewMemberHandler(&memberManagerStub{}).RegisterRoutes(group)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/projects/project-a/members", `{"user_id":"user-a","role":"owner"}`},
		{http.MethodPost, "/projects/project-a/members", `{"user_id":"user-a"}`},
		{http.MethodPatch, "/projects/project-a/members/user-a", `{"role":"Admin"}`},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s %s %s = %d, want 400: %s", tc.method, tc.path, tc.body, rec.Code, rec.Body.String())
		}
	}
}

// brokenUserDirectory is a user store that does not answer.
type brokenUserDirectory struct{ userDirectoryStub }

func (brokenUserDirectory) GetUser(context.Context, string) (*security.User, error) {
	return nil, errors.New("users: disk I/O error")
}

func (brokenUserDirectory) FindUser(context.Context, string) (*security.User, error) {
	return nil, errors.New("users: disk I/O error")
}

// TestAddMemberDoesNotCallAStoreFailureAnUnknownUser: a user lookup that
// fails is a 500 without the cause, by username and by id; it is not
// "user not found".
func TestAddMemberDoesNotCallAStoreFailureAnUnknownUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/projects/:project_id", func(c *gin.Context) {
		c.Request = c.Request.WithContext(WithContext(c.Request.Context(), Context{ID: c.Param("project_id"), Role: security.ProjectRoleAdmin}))
	})
	NewMemberHandler(&memberManagerStub{}, &brokenUserDirectory{}).RegisterRoutes(group)
	for _, body := range []string{`{"username":"alice","role":"viewer"}`, `{"user_id":"user-a","role":"viewer"}`} {
		req := httptest.NewRequest(http.MethodPost, "/projects/project-a/members", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "disk") {
			t.Errorf("add %s: status=%d body=%s, want 500 without the cause", body, rec.Code, rec.Body.String())
		}
	}
}
