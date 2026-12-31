package execplane

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gopkg.in/yaml.v3"

	"github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/controlplane"
	"github.com/loykin/piper/internal/security"
)

// declaredProjectRoles reads the minimum role of every project route from
// openapi.yaml: x-piper-role on each operation under /api/projects/{project_id}/
// (keyed by "<METHOD> <gin path>"), and x-piper-browser-routes for the browser
// routes and MCP the spec does not document as operations (keyed by gin path;
// every method at the path shares one guard). A missing or unknown role fails
// the test.
func declaredProjectRoles(t *testing.T) (operations, browserRoutes map[string]security.ProjectRole) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot, "docs", "reference", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		BrowserRoutes []struct {
			Path string `yaml:"path"`
			Role string `yaml:"role"`
		} `yaml:"x-piper-browser-routes"`
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	param := regexp.MustCompile(`\{([^}]+)\}`)
	operations = map[string]security.ProjectRole{}
	for path, ops := range spec.Paths {
		if !strings.HasPrefix(path, "/api/projects/{project_id}/") {
			continue
		}
		ginPath := param.ReplaceAllString(path, ":$1")
		ginPath = strings.Replace(ginPath, "/artifacts/:path", "/artifacts/*path", 1)
		ginPath = strings.Replace(ginPath, "/tables/:path", "/tables/*path", 1)
		ginPath = strings.Replace(ginPath, "/files/:path", "/files/*path", 1)
		ginPath = strings.Replace(ginPath, "/experiment-charts/:experiment", "/experiment-charts/*experiment", 1)
		for method, node := range ops {
			switch method {
			case "get", "post", "put", "patch", "delete":
			default:
				continue
			}
			var op struct {
				Role string `yaml:"x-piper-role"`
			}
			if err := node.Decode(&op); err != nil {
				t.Fatal(err)
			}
			role, err := security.ParseProjectRole(op.Role)
			if err != nil {
				t.Errorf("openapi.yaml %s %s: x-piper-role: %v", strings.ToUpper(method), path, err)
				continue
			}
			operations[strings.ToUpper(method)+" "+ginPath] = role
		}
	}
	browserRoutes = map[string]security.ProjectRole{}
	for _, route := range spec.BrowserRoutes {
		role, err := security.ParseProjectRole(route.Role)
		if err != nil {
			t.Errorf("openapi.yaml x-piper-browser-routes %s: role: %v", route.Path, err)
			continue
		}
		ginPath := param.ReplaceAllString(route.Path, ":$1")
		if strings.HasSuffix(ginPath, "/:path") {
			ginPath = strings.TrimSuffix(ginPath, ":path") + "*path"
		}
		browserRoutes[ginPath] = role
	}
	return operations, browserRoutes
}

// TestProjectRoutesEnforceDeclaredRole walks every project route a client
// reaches through the Home (its own member routes and the Member project
// router it relays to, browser proxies and MCP included) with built-in auth.
// Each route must declare its minimum role in openapi.yaml (x-piper-role, or
// x-piper-browser-routes), and the server must enforce exactly that:
// a caller one role below gets 403 (below viewer: a signed-in user who is
// not a member, and no identity gets 401), a caller at the role does not.
// Every declared operation must be registered, so a stale spec entry (which
// the UI's generated role table would still carry) fails too. The requests
// name unknown resources, so an allowed call answers 400 or 404 and changes
// nothing; a 5xx fails, since it hides whether the guard let the call through.
func TestProjectRoutesEnforceDeclaredRole(t *testing.T) {
	var provider *auth.Provider
	factory := func(deps controlplane.AuthDependencies) (controlplane.AuthConfig, error) {
		cfg, err := builtInAuthFactory(deps)
		provider, _ = cfg.Authorizer.(*auth.Provider)
		return cfg, err
	}
	cfg := Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{Type: RuntimeBaremetal}}
	p := newTestPiperWithAuth(t, cfg, controlplane.AuthConfig{Factory: factory})
	ctx := context.Background()
	const projectID = "roles"
	if err := p.seedProject(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	engine := homeOf(p).router(nil, controlplane.Routing{HomeID: "home-test"}).(*gin.Engine)

	// One signed-in user per role; role 0 is a user with no membership.
	tokens := map[security.ProjectRole]string{}
	for _, role := range []security.ProjectRole{0, security.ProjectRoleViewer, security.ProjectRoleMember, security.ProjectRoleAdmin} {
		name := "outsider"
		if role != 0 {
			name = role.String()
		}
		user, err := provider.CreateUser(ctx, security.CreateUserInput{Username: name, Password: "password-" + name})
		if err != nil {
			t.Fatal(err)
		}
		if role != 0 {
			if err := provider.AddMember(ctx, &security.ProjectMember{ProjectID: projectID, UserID: user.ID, Role: role.String()}); err != nil {
				t.Fatal(err)
			}
		}
		login, err := provider.Login(ctx, name, "password-"+name)
		if err != nil {
			t.Fatal(err)
		}
		tokens[role] = login.AccessToken
	}

	serve := func(method, path, token string) *httptest.ResponseRecorder {
		// The event stream answers until its client goes away.
		reqCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		defer cancel()
		req := httptest.NewRequestWithContext(reqCtx, method, path, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}

	declared, browserRoutes := declaredProjectRoles(t)
	routes := homeVisibleRoutes(p, engine)
	registered := map[string]bool{}
	counts := map[security.ProjectRole]int{}
	for _, route := range routes {
		if !strings.HasPrefix(route.Path, "/api/projects/:project_id/") && !strings.HasPrefix(route.Path, "/projects/:project_id/") {
			continue
		}
		switch route.Method {
		case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			continue // the proxies' other methods share the GET route's guard
		}
		registered[route.Method+" "+route.Path] = true
		role, ok := declared[route.Method+" "+route.Path]
		if !ok {
			role, ok = browserRoutes[route.Path]
		}
		if !ok {
			t.Errorf("%s %s declares no role: add x-piper-role to openapi.yaml (or, for a browser route outside the documented API, to x-piper-browser-routes)", route.Method, route.Path)
			continue
		}
		counts[role]++
		path := fillUnknownIDs(route.Path, projectID)
		if rec := serve(route.Method, path, tokens[role-1]); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s as %s answered %d, want 403 (declared %s): %s", route.Method, route.Path, roleName(role-1), rec.Code, role, rec.Body.String())
		}
		if rec := serve(route.Method, path, tokens[role]); rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized || rec.Code >= http.StatusInternalServerError {
			t.Errorf("%s %s as %s answered %d, want the route's own answer (declared %s): %s", route.Method, route.Path, role, rec.Code, role, rec.Body.String())
		}
		if role == security.ProjectRoleViewer {
			if rec := serve(route.Method, path, ""); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s with no identity answered %d, want 401", route.Method, route.Path, rec.Code)
			}
		}
	}
	for operation := range declared {
		if !registered[operation] {
			t.Errorf("openapi.yaml declares %s (x-piper-role), which is not registered", operation)
		}
	}
	for path := range browserRoutes {
		if !hasRoutePath(routes, path) {
			t.Errorf("openapi.yaml x-piper-browser-routes lists %s, which is not registered", path)
		}
	}
	t.Logf("routes checked per role: viewer %d, member %d, admin %d",
		counts[security.ProjectRoleViewer], counts[security.ProjectRoleMember], counts[security.ProjectRoleAdmin])
}

// fillUnknownIDs fills a route path with projectID and an unknown value
// for every other parameter.
func fillUnknownIDs(path, projectID string) string {
	parts := strings.Split(path, "/")
	for i, seg := range parts {
		switch {
		case seg == ":project_id":
			parts[i] = projectID
		case strings.HasPrefix(seg, ":"), strings.HasPrefix(seg, "*"):
			parts[i] = "missing"
		}
	}
	return strings.Join(parts, "/")
}

func roleName(role security.ProjectRole) string {
	if role == 0 {
		return "a signed-in non-member"
	}
	return role.String()
}

func hasRoutePath(routes []gin.RouteInfo, path string) bool {
	for _, route := range routes {
		if route.Path == path {
			return true
		}
	}
	return false
}
