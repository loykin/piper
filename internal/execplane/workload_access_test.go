package execplane

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"k8s.io/client-go/kubernetes/fake"

	"github.com/loykin/piper/internal/access"
	"github.com/loykin/piper/internal/controlplane"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

func newK8sTestPiper(t *testing.T, auth controlplane.AuthConfig, metricsToken string) *App {
	t.Helper()
	return newTestPiperWithAuth(t, Config{
		OutputDir: t.TempDir(),
		Server:    ServerConfig{MetricsToken: metricsToken},
		Runtime: RuntimeConfig{
			Type:        RuntimeK8s,
			WorkloadURL: "http://piper:8080",
			K8s:         K8sRuntimeConfig{Client: fake.NewSimpleClientset(), Namespaces: []string{"runs"}, PipelineRunnerImage: "piper:test"},
		},
	}, auth)
}

// projectToken is the project token p's /store accepts for projectID.
func projectToken(ctx context.Context, p *App, projectID string) (string, error) {
	tokens := access.Tokens{Key: []byte(p.cfg.Server.WorkloadKey), Projects: p.repos.Project}
	return tokens.Token(ctx, projectID)
}

func serveWorkload(h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// /store is mounted for docker and k8s (any backend), scoped to the
// token's project; baremetal has no /store.
func TestWorkloadStoreRoutes(t *testing.T) {
	bm := newTestPiper(t, Config{OutputDir: t.TempDir()})
	if rec := serveWorkload(bm.WorkloadHandler(), http.MethodGet, "/store/"+objectkey.Project(project.DefaultID)+"x", "", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("baremetal /store = %d, want 404 (not mounted)", rec.Code)
	}

	p := newK8sTestPiper(t, controlplane.AuthConfig{}, "")
	ctx := context.Background()
	for _, id := range []string{"proj-a", "proj-b"} {
		if err := p.seedProject(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	token, err := projectToken(ctx, p, "proj-a")
	if err != nil {
		t.Fatal(err)
	}
	h := p.WorkloadHandler()
	own := "/store/" + objectkey.Artifact("proj-a", "run-1", "s", "a")
	other := "/store/" + objectkey.Artifact("proj-b", "run-1", "s", "a")
	if rec := serveWorkload(h, http.MethodPut, own, token, "bytes"); rec.Code != http.StatusNoContent {
		t.Fatalf("PUT own = %d: %s", rec.Code, rec.Body)
	}
	if rec := serveWorkload(h, http.MethodGet, own, token, ""); rec.Code != http.StatusOK || rec.Body.String() != "bytes" {
		t.Fatalf("GET own = %d %q", rec.Code, rec.Body)
	}
	if rec := serveWorkload(h, http.MethodPut, other, token, "x"); rec.Code != http.StatusForbidden {
		t.Fatalf("PUT other project = %d, want 403", rec.Code)
	}
	if rec := serveWorkload(h, http.MethodGet, own, "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("GET without token = %d, want 401", rec.Code)
	}
	if rec := serveWorkload(h, http.MethodDelete, own, token, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("DELETE = %d, want 404 (no route)", rec.Code)
	}
}

// /metrics takes only server.metrics_token, on both listeners: never a
// session (not even a system admin's), a project token or the workload key.
func TestMetricsAuthAcceptsMetricsTokenOnly(t *testing.T) {
	admin := &testSecurityProvider{identity: &security.Identity{ID: "admin"}}
	p := newK8sTestPiper(t, controlplane.AuthConfig{Authenticator: admin, Authorizer: admin}, "metrics-secret")
	defaultToken, err := projectToken(context.Background(), p, project.DefaultID)
	if err != nil {
		t.Fatal(err)
	}
	for name, h := range map[string]http.Handler{"workload": p.WorkloadHandler(), "control": p.Handler(nil)} {
		if rec := serveWorkload(h, http.MethodGet, "/metrics", "metrics-secret", ""); rec.Code != http.StatusOK {
			t.Fatalf("%s: metrics token = %d, want 200", name, rec.Code)
		}
		for _, token := range []string{"", defaultToken, "test-workload-key", "wrong"} {
			if rec := serveWorkload(h, http.MethodGet, "/metrics", token, ""); rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s: /metrics with %q (admin session) = %d, want 401", name, token, rec.Code)
			}
		}
	}
	// The run/queue collector is on the workload listener only.
	if rec := serveWorkload(p.WorkloadHandler(), http.MethodGet, "/metrics", "metrics-secret", ""); !strings.Contains(rec.Body.String(), "piper_queue_runs") {
		t.Fatalf("workload /metrics lacks the run/queue collector")
	}
	if rec := serveWorkload(p.Handler(nil), http.MethodGet, "/metrics", "metrics-secret", ""); strings.Contains(rec.Body.String(), "piper_queue_runs") {
		t.Fatalf("control /metrics serves the run/queue collector")
	}
}
