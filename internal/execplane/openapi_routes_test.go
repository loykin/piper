package execplane

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/controlplane"

	"github.com/gin-gonic/gin"
	"gopkg.in/yaml.v3"
)

// TestOpenAPIMatchesRegisteredRoutes keeps docs/reference/openapi.yaml honest: every
// JSON API route the server registers must be documented, and every
// documented operation must still exist. The router is built the way
// `piper server` builds it (built-in auth, Home directory routes enabled)
// and joined with the Member project router it relays to, so the
// comparison covers the full production route set.
func TestOpenAPIMatchesRegisteredRoutes(t *testing.T) {
	p := newTestPiperWithAuth(t, Config{
		OutputDir: t.TempDir(),
		Runtime:   RuntimeConfig{Type: RuntimeBaremetal},
	}, controlplane.AuthConfig{Factory: builtInAuthFactory})
	engine := homeOf(p).router(nil, controlplane.Routing{HomeID: "home-test"}).(*gin.Engine)

	// The documented API is the union of the Home's own routes and the
	// Member project router's routes the Home relays.
	_, browserRoutes := declaredProjectRoles(t)
	registered := map[string]bool{}
	for _, r := range homeVisibleRoutes(p, engine) {
		// Only the JSON API is contract-documented. Reverse proxies,
		// the workload /store, the SPA, and scrape/health endpoints are not,
		// and the browser routes under /api (MCP) are declared in
		// x-piper-browser-routes instead.
		if !strings.HasPrefix(r.Path, "/api/") && r.Path != "/health" {
			continue
		}
		if _, browser := browserRoutes[r.Path]; browser {
			continue
		}
		registered[r.Method+" "+r.Path] = true
	}

	raw, err := os.ReadFile(filepath.Join(repoRoot, "docs", "reference", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	param := regexp.MustCompile(`\{([^}]+)\}`)
	documented := map[string]bool{}
	for path, ops := range spec.Paths {
		ginPath := param.ReplaceAllString(path, ":$1")
		// OpenAPI can't express gin's catch-all; document it as {path}.
		ginPath = strings.Replace(ginPath, "/artifacts/:path", "/artifacts/*path", 1)
		ginPath = strings.Replace(ginPath, "/tables/:path", "/tables/*path", 1)
		ginPath = strings.Replace(ginPath, "/files/:path", "/files/*path", 1)
		ginPath = strings.Replace(ginPath, "/experiment-charts/:experiment", "/experiment-charts/*experiment", 1)
		for method := range ops {
			switch method {
			case "get", "post", "put", "patch", "delete":
				documented[strings.ToUpper(method)+" "+ginPath] = true
			}
		}
	}

	var undocumented, stale []string
	for k := range registered {
		if !documented[k] {
			undocumented = append(undocumented, k)
		}
	}
	for k := range documented {
		if !registered[k] {
			stale = append(stale, k)
		}
	}
	sort.Strings(undocumented)
	sort.Strings(stale)
	if len(undocumented) > 0 {
		t.Errorf("routes missing from docs/reference/openapi.yaml:\n  %s", strings.Join(undocumented, "\n  "))
	}
	if len(stale) > 0 {
		t.Errorf("docs/reference/openapi.yaml documents routes the server no longer registers:\n  %s", strings.Join(stale, "\n  "))
	}
}
