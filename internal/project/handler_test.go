package project

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/security"
)

type memoryRepo struct {
	projects map[string]*Project
}

func (r *memoryRepo) Create(_ context.Context, p *Project) error {
	copyProject := *p
	r.projects[p.ID] = &copyProject
	return nil
}

func (r *memoryRepo) Get(_ context.Context, id string) (*Project, error) {
	return r.projects[id], nil
}

// List answers in directory order (created_at), as the real repository does.
func (r *memoryRepo) List(context.Context) ([]*Project, error) {
	out := make([]*Project, 0, len(r.projects))
	for _, p := range r.projects {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (r *memoryRepo) Delete(_ context.Context, id string) error {
	delete(r.projects, id)
	return nil
}

func TestProjectCRUD(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &memoryRepo{projects: map[string]*Project{
		DefaultID: {ID: DefaultID, Name: "Default"},
	}}
	router := gin.New()
	NewHandlerWithDirectory(repo, nil, nil, nil).RegisterRoutes(router.Group("/api"))

	body, _ := json.Marshal(map[string]string{"id": "team-a", "name": "Team A"})
	create := httptest.NewRecorder()
	router.ServeHTTP(create, httptest.NewRequest(http.MethodPost, "/api/projects", bytes.NewReader(body)))
	if create.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", create.Code, create.Body.String())
	}

	get := httptest.NewRecorder()
	router.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/api/projects/team-a", nil))
	if get.Code != http.StatusOK {
		t.Fatalf("get status = %d: %s", get.Code, get.Body.String())
	}

	deleteRec := httptest.NewRecorder()
	router.ServeHTTP(deleteRec, httptest.NewRequest(http.MethodDelete, "/api/projects/team-a", nil))
	if deleteRec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d: %s", deleteRec.Code, deleteRec.Body.String())
	}
}

func TestProjectCreateResolvesOwnerMember(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &memoryRepo{projects: map[string]*Project{DefaultID: {ID: DefaultID, Name: "Default"}}}
	router := gin.New()
	NewHandlerWithDirectory(repo, nil, func(projectID, requested string) (string, error) {
		if projectID != "team-gpu" || requested != "member-gpu" {
			t.Fatalf("owner resolver args = %q, %q", projectID, requested)
		}
		return requested, nil
	}, nil).RegisterRoutes(router.Group("/api"))
	body := []byte(`{"id":"team-gpu","name":"GPU","owner_member_id":"member-gpu"}`)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/projects", bytes.NewReader(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got := repo.projects["team-gpu"].OwnerMemberID; got != "member-gpu" {
		t.Fatalf("OwnerMemberID = %q", got)
	}
}

func TestProjectCreateUsesDirectoryCreator(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &memoryRepo{projects: map[string]*Project{DefaultID: {ID: DefaultID, Name: "Default"}}}
	router := gin.New()
	created := false
	NewHandlerWithDirectory(repo, nil, nil, func(ctx context.Context, value *Project, actorID string) error {
		created = true
		if value.ID != "team-a" || value.OwnerMemberID != LocalMemberID || actorID != "" {
			t.Fatalf("directory create value=%#v actor=%q", value, actorID)
		}
		return repo.Create(ctx, value)
	}).RegisterRoutes(router.Group("/api"))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/projects", bytes.NewReader([]byte(`{"id":"team-a","name":"Team A"}`))))
	if rec.Code != http.StatusCreated || !created {
		t.Fatalf("status=%d created=%v body=%s", rec.Code, created, rec.Body.String())
	}
}

func TestDeleteProjectProtectsDefaultAndLastProject(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &memoryRepo{projects: map[string]*Project{
		DefaultID: {ID: DefaultID, Name: "Default"},
		"team-a":  {ID: "team-a", Name: "Team A"},
	}}
	router := gin.New()
	NewHandlerWithDirectory(repo, nil, nil, nil).RegisterRoutes(router.Group("/api"))

	defaultRec := httptest.NewRecorder()
	router.ServeHTTP(defaultRec, httptest.NewRequest(http.MethodDelete, "/api/projects/default", nil))
	if defaultRec.Code != http.StatusBadRequest {
		t.Fatalf("default delete status = %d, want 400", defaultRec.Code)
	}

	delete(repo.projects, DefaultID)
	lastRec := httptest.NewRecorder()
	router.ServeHTTP(lastRec, httptest.NewRequest(http.MethodDelete, "/api/projects/team-a", nil))
	if lastRec.Code != http.StatusConflict {
		t.Fatalf("last delete status = %d, want 409", lastRec.Code)
	}
}

func TestDeleteProjectRequiresStatsPurgeSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &memoryRepo{projects: map[string]*Project{
		DefaultID: {ID: DefaultID, Name: "Default"},
		"team-a":  {ID: "team-a", Name: "Team A", OwnerMemberID: "member-a"},
	}}
	router := gin.New()
	handler := NewHandlerWithDirectory(repo, nil, nil, nil).WithBeforeDelete(func(_ context.Context, value *Project) error {
		if value.ID != "team-a" || value.OwnerMemberID != "member-a" {
			t.Fatalf("purge project = %+v", value)
		}
		return errors.New("stats purge unavailable")
	})
	handler.RegisterRoutes(router.Group("/api"))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/projects/team-a", nil))
	if rec.Code != http.StatusServiceUnavailable || repo.projects["team-a"] == nil {
		t.Fatalf("status=%d project=%+v body=%s", rec.Code, repo.projects["team-a"], rec.Body.String())
	}
}

func TestCreateProjectRejectsInvalidID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewHandlerWithDirectory(&memoryRepo{projects: map[string]*Project{}}, nil, nil, nil).RegisterRoutes(router.Group("/api"))

	body, _ := json.Marshal(map[string]string{"id": "../team", "name": "Team"})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/projects", bytes.NewReader(body)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

// rolesAuthorizer is an Authorizer for one identity: a system admin, or a
// member of the projects in roles.
type rolesAuthorizer struct {
	systemAdmin bool
	roles       map[string]security.ProjectRole
}

func (a rolesAuthorizer) ListProjectRoles(context.Context, *security.Identity) (map[string]security.ProjectRole, error) {
	return a.roles, nil
}

func (a rolesAuthorizer) ProjectRole(_ context.Context, _ *security.Identity, projectID string) (security.ProjectRole, error) {
	if a.systemAdmin {
		return security.ProjectRoleAdmin, nil
	}
	if role, ok := a.roles[projectID]; ok {
		return role, nil
	}
	return 0, &security.RefusedError{Reason: "no access"}
}

func (a rolesAuthorizer) AuthorizeSystem(context.Context, *security.Identity) error {
	if a.systemAdmin {
		return nil
	}
	return &security.RefusedError{Reason: "system admin required"}
}

// brokenSystemAuthorizer cannot tell whether the caller is a system admin.
type brokenSystemAuthorizer struct{ rolesAuthorizer }

func (brokenSystemAuthorizer) AuthorizeSystem(context.Context, *security.Identity) error {
	return errors.New("users: disk I/O error")
}

// TestProjectListFailsWhenTheAuthorizerDoes: only a refusal makes the caller
// a plain member; a failed check is a 500, not a shorter list.
func TestProjectListFailsWhenTheAuthorizerDoes(t *testing.T) {
	rec := httptest.NewRecorder()
	projectRouter(orderedDirectory(), brokenSystemAuthorizer{rolesAuthorizer{roles: map[string]security.ProjectRole{"b": security.ProjectRoleMember}}}).
		ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/projects", nil))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "disk") {
		t.Fatalf("status=%d body=%s, want 500 without the cause", rec.Code, rec.Body.String())
	}
}

// orderedDirectory holds three projects created in the order c, a, b, plus
// the reserved system project.
func orderedDirectory() *memoryRepo {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return &memoryRepo{projects: map[string]*Project{
		"c":      {ID: "c", Name: "C", CreatedAt: base},
		"a":      {ID: "a", Name: "A", CreatedAt: base.Add(time.Minute)},
		"b":      {ID: "b", Name: "B", CreatedAt: base.Add(2 * time.Minute)},
		SystemID: {ID: SystemID, Name: "System", CreatedAt: base.Add(-time.Minute)},
	}}
}

func projectRouter(repo Repository, authorizer security.Authorizer) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	if authorizer != nil {
		router.Use(func(c *gin.Context) {
			c.Request = c.Request.WithContext(security.WithIdentity(c.Request.Context(), &security.Identity{ID: "user-1"}))
			c.Next()
		})
	}
	NewHandlerWithDirectory(repo, authorizer, nil, nil).RegisterRoutes(router.Group("/api"))
	return router
}

// TestProjectListIsFilteredOrderedAndCarriesRole: a member sees only its
// projects, in directory order, each with its role; a system admin (decided
// by the Authorizer, not by Identity.SystemAdmin) and trusted mode see every
// project as admin. Each carries the caller's membership role, "-" for
// none. The reserved project is hidden.
func TestProjectListIsFilteredOrderedAndCarriesRole(t *testing.T) {
	for _, tc := range []struct {
		name       string
		authorizer security.Authorizer
		want       string
	}{
		{"member", rolesAuthorizer{roles: map[string]security.ProjectRole{"b": security.ProjectRoleMember, "c": security.ProjectRoleViewer}}, "c:viewer/viewer b:member/member"},
		{"system admin", rolesAuthorizer{systemAdmin: true, roles: map[string]security.ProjectRole{"b": security.ProjectRoleViewer}}, "c:admin/- a:admin/- b:admin/viewer"},
		{"trusted", nil, "c:admin/- a:admin/- b:admin/-"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Repeat: a map-ordered answer would differ between requests.
			for range 10 {
				rec := httptest.NewRecorder()
				projectRouter(orderedDirectory(), tc.authorizer).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/projects", nil))
				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
				}
				var projects []Response
				if err := json.NewDecoder(rec.Body).Decode(&projects); err != nil {
					t.Fatal(err)
				}
				got := ""
				for i, p := range projects {
					if i > 0 {
						got += " "
					}
					got += p.ID + ":" + p.Role + "/" + membershipOf(p)
				}
				if got != tc.want {
					t.Fatalf("projects = %q, want %q", got, tc.want)
				}
			}
		})
	}
}

func membershipOf(p Response) string {
	if p.MembershipRole == nil {
		return "-"
	}
	return *p.MembershipRole
}

// A system admin's project carries role admin and their own membership
// role, or none.
func TestProjectGetCarriesMembershipRole(t *testing.T) {
	router := projectRouter(orderedDirectory(), rolesAuthorizer{systemAdmin: true, roles: map[string]security.ProjectRole{"a": security.ProjectRoleViewer}})
	for path, want := range map[string]string{"/api/projects/a": "admin/viewer", "/api/projects/b": "admin/-"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		var p Response
		if err := json.NewDecoder(rec.Body).Decode(&p); err != nil || p.Role+"/"+membershipOf(p) != want {
			t.Fatalf("GET %s = %d %+v (%v), want %s", path, rec.Code, p, err, want)
		}
	}
}

// TestProjectGetCarriesRoleAndAnswersNotFoundFirst: GET /projects/{p}
// answers the caller's role; an unknown project is 404 before the role
// check, a project the caller is not a member of is 403.
func TestProjectGetCarriesRoleAndAnswersNotFoundFirst(t *testing.T) {
	router := projectRouter(orderedDirectory(), rolesAuthorizer{roles: map[string]security.ProjectRole{"a": security.ProjectRoleMember}})
	for _, tc := range []struct {
		path string
		code int
		role string
	}{
		{"/api/projects/a", http.StatusOK, "member"},
		{"/api/projects/b", http.StatusForbidden, ""},
		{"/api/projects/missing", http.StatusNotFound, ""},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != tc.code {
			t.Fatalf("GET %s = %d, want %d: %s", tc.path, rec.Code, tc.code, rec.Body.String())
		}
		if tc.role != "" {
			var p Response
			if err := json.NewDecoder(rec.Body).Decode(&p); err != nil || p.Role != tc.role {
				t.Fatalf("GET %s role = %q (%v), want %q", tc.path, p.Role, err, tc.role)
			}
		}
	}
}
