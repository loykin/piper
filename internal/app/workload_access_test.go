package app

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes/fake"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/security"
)

func newK8sTestPiper(t *testing.T, auth AuthConfig, metricsToken string) *App {
	t.Helper()
	return newTestPiper(t, Config{
		OutputDir: t.TempDir(),
		Auth:      auth,
		Server:    ServerConfig{MetricsToken: metricsToken},
		Runtime: RuntimeConfig{
			Type:        RuntimeK8s,
			WorkloadURL: "http://piper:8080",
			K8s:         K8sRuntimeConfig{Client: fake.NewSimpleClientset(), Namespaces: []string{"runs"}, PipelineRunnerImage: "piper:test"},
		},
	})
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

	p := newK8sTestPiper(t, AuthConfig{}, "")
	ctx := context.Background()
	for _, id := range []string{"proj-a", "proj-b"} {
		if err := p.repos.Project.Create(ctx, &project.Project{ID: id, Name: id}); err != nil {
			t.Fatal(err)
		}
	}
	token, err := p.access.Token(ctx, "proj-a")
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
	p := newK8sTestPiper(t, AuthConfig{Authenticator: admin, Authorizer: admin}, "metrics-secret")
	projectToken, err := p.access.Token(context.Background(), project.DefaultID)
	if err != nil {
		t.Fatal(err)
	}
	for name, h := range map[string]http.Handler{"workload": p.WorkloadHandler(), "control": p.Handler(nil)} {
		if rec := serveWorkload(h, http.MethodGet, "/metrics", "metrics-secret", ""); rec.Code != http.StatusOK {
			t.Fatalf("%s: metrics token = %d, want 200", name, rec.Code)
		}
		for _, token := range []string{"", projectToken, "test-workload-key", "wrong"} {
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

// Serve runs two listeners. The workload listener serves only /store,
// /metrics and /health: in trusted mode a workload holding a valid project
// token gets 404 for /api, the UI and project proxies there. The control
// listener has no /store.
func TestWorkloadListenerServesOnlyWorkloadRoutes(t *testing.T) {
	controlAddr, workloadAddr := freeAddr(t), freeAddr(t)
	p := newK8sTestPiper(t, AuthConfig{Trusted: true}, "metrics-secret")
	p.cfg.Server.Addr = controlAddr
	p.cfg.Runtime.WorkloadAddr = workloadAddr
	ctx, cancel := context.WithCancel(context.Background())
	serveErr := make(chan error, 1)
	go func() { serveErr <- p.Serve(ctx, ServeOption{}) }()
	t.Cleanup(func() {
		cancel()
		if err := <-serveErr; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	control, workload := "http://"+controlAddr, "http://"+workloadAddr
	waitListening(t, control+"/health", serveErr)
	waitListening(t, workload+"/health", serveErr)

	token, err := p.access.Token(ctx, project.DefaultID)
	if err != nil {
		t.Fatal(err)
	}
	own := "/store/" + objectkey.Artifact(project.DefaultID, "run-1", "s", "a")
	for _, tc := range []struct {
		base, method, path, token string
		want                      int
	}{
		{workload, http.MethodPut, own, token, http.StatusNoContent},
		{workload, http.MethodGet, own, token, http.StatusOK},
		{workload, http.MethodGet, own, "", http.StatusUnauthorized},
		{workload, http.MethodGet, "/api/projects/" + project.DefaultID, token, http.StatusNotFound},
		{workload, http.MethodGet, "/api/projects/" + project.DefaultID + "/runs", token, http.StatusNotFound},
		{workload, http.MethodGet, "/api/projects", token, http.StatusNotFound},
		{workload, http.MethodGet, "/ui/", token, http.StatusNotFound},
		{workload, http.MethodGet, "/projects/" + project.DefaultID + "/notebooks/nb/proxy/", token, http.StatusNotFound},
		{workload, http.MethodGet, "/metrics", "metrics-secret", http.StatusOK},
		{control, http.MethodGet, own, token, http.StatusNotFound},
		{control, http.MethodPut, own, token, http.StatusNotFound},
		{control, http.MethodGet, "/api/projects/" + project.DefaultID, "", http.StatusOK},
		{control, http.MethodGet, "/metrics", "metrics-secret", http.StatusOK},
	} {
		req, err := http.NewRequest(tc.method, tc.base+tc.path, strings.NewReader("bytes"))
		if err != nil {
			t.Fatal(err)
		}
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("%s %s%s = %d, want %d", tc.method, tc.base, tc.path, resp.StatusCode, tc.want)
		}
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func waitListening(t *testing.T, url string, serveErr <-chan error) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-serveErr:
			t.Fatalf("Serve stopped: %v", err)
		default:
		}
		if resp, err := http.Get(url); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s never became healthy", url)
}
