package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes/fake"

	"github.com/loykin/piper/internal/controlplane"
	"github.com/loykin/piper/internal/execplane"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/store"
)

// newTestApp builds a Home from cfg in trusted mode with test secrets.
func newTestApp(t *testing.T, cfg Config) *App {
	t.Helper()
	cfg = withTestDefaults(cfg)
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	return a
}

func withTestDefaults(cfg Config) Config {
	if cfg.OutputDir == "" {
		panic("withTestDefaults: OutputDir is required")
	}
	if !cfg.Auth.Trusted && cfg.Auth.Factory == nil && cfg.Auth.Authenticator == nil {
		cfg.Auth.Trusted = true
	}
	if cfg.HasExecutionPlane() {
		cfg.Server.AllowInsecureDevKey = true
		if cfg.Server.WorkloadKey == "" {
			cfg.Server.WorkloadKey = "test-workload-key"
		}
	}
	return cfg
}

func serve(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func postProject(h http.Handler, projectID, ownerMemberID string) *httptest.ResponseRecorder {
	return serve(h, http.MethodPost, "/api/projects", fmt.Sprintf(`{"id":%q,"name":%q,"owner_member_id":%q}`, projectID, projectID, ownerMemberID))
}

// A Home with a runtime seeds the default project on its Local Member: the
// Local Member's own row (its project API answers) and the directory entry
// it owns. Each plane has its own SQLite file under the output directory.
func TestNewEnsuresDefaultProject(t *testing.T) {
	a := newTestApp(t, Config{OutputDir: t.TempDir(), Runtime: execplane.RuntimeConfig{Type: RuntimeBaremetal}})
	h := a.Handler(nil)
	rec := serve(h, http.MethodGet, "/api/projects/"+project.DefaultID, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"owner_member_id":"`+project.LocalMemberID+`"`) {
		t.Fatalf("default directory entry = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := serve(h, http.MethodGet, "/api/projects/"+project.DefaultID+"/runs", ""); rec.Code != http.StatusOK {
		t.Fatalf("default project on the Local Member = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := serve(h, http.MethodGet, "/api/projects/"+project.SystemID, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("system project in the directory = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	for _, name := range []string{"control.db", "execution.db"} {
		if _, err := os.Stat(filepath.Join(a.Config().OutputDir, name)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if !a.HasLocalMember() {
		t.Fatal("HasLocalMember = false on a Home with a runtime")
	}
}

// A Home without runtime.type runs no Local Member: no execution database,
// an empty directory, no member-local, and a project create must name its
// owner.
func TestControlPlaneOnlyHome(t *testing.T) {
	outputDir := t.TempDir()
	a := newTestApp(t, Config{OutputDir: outputDir})
	if a.HasLocalMember() {
		t.Fatal("HasLocalMember = true without a runtime")
	}
	if _, err := os.Stat(filepath.Join(outputDir, "execution.db")); !os.IsNotExist(err) {
		t.Fatalf("execution.db stat = %v, want it absent", err)
	}
	if _, err := a.Execution(); !errors.Is(err, ErrNoExecutionPlane) {
		t.Fatalf("Execution() = %v, want ErrNoExecutionPlane", err)
	}
	if err := a.ServeWorkload(context.Background()); !errors.Is(err, ErrNoExecutionPlane) {
		t.Fatalf("ServeWorkload = %v, want ErrNoExecutionPlane", err)
	}
	h := a.Handler(nil)
	if rec := serve(h, http.MethodGet, "/api/projects", ""); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("GET /api/projects = %d: %s, want an empty directory", rec.Code, rec.Body.String())
	}
	rec := postProject(h, "no-owner", "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "owner_member_id is required: this Home has no Local Member") {
		t.Fatalf("create without owner = %d: %s, want 400", rec.Code, rec.Body.String())
	}
	if rec := postProject(h, "local-owner", project.LocalMemberID); rec.Code != http.StatusBadRequest {
		t.Fatalf("create owned by member-local = %d: %s, want 400", rec.Code, rec.Body.String())
	}
	if rec := serve(h, http.MethodGet, "/api/system/federation/members/"+project.LocalMemberID+"/settings", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("member-local settings = %d: %s, want 404", rec.Code, rec.Body.String())
	}
	if rec := serve(a.WorkloadHandler(), http.MethodGet, "/health", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("workload handler without an execution plane = %d, want 404", rec.Code)
	}
}

// A Member opens only the execution database and serves no control
// listener; it takes no control-plane configuration.
func TestNewMember(t *testing.T) {
	outputDir := t.TempDir()
	cfg := withTestDefaults(Config{OutputDir: outputDir, Runtime: execplane.RuntimeConfig{Type: RuntimeBaremetal}})
	cfg.Auth = controlplane.AuthConfig{}
	a, err := NewMember(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	if _, err := os.Stat(filepath.Join(outputDir, "control.db")); !os.IsNotExist(err) {
		t.Fatalf("control.db stat = %v, want it absent", err)
	}
	if _, err := os.Stat(filepath.Join(outputDir, "execution.db")); err != nil {
		t.Fatalf("execution.db: %v", err)
	}
	if err := a.Serve(context.Background(), ServeOption{}); !errors.Is(err, ErrNoControlPlane) {
		t.Fatalf("Serve on a Member = %v, want ErrNoControlPlane", err)
	}
	if rec := serve(a.Handler(nil), http.MethodGet, "/api/projects", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("Member Handler = %d, want 404", rec.Code)
	}
	if a.HasLocalMember() {
		t.Fatal("HasLocalMember = true on a Member")
	}

	for name, bad := range map[string]Config{
		"no runtime": {OutputDir: t.TempDir()},
		"control db": {OutputDir: t.TempDir(), Runtime: cfg.Runtime, DB: DBConfig{Control: store.DBConfig{Path: "x.db"}}},
		"auth factory": {OutputDir: t.TempDir(), Runtime: cfg.Runtime, Auth: controlplane.AuthConfig{Factory: func(controlplane.AuthDependencies) (controlplane.AuthConfig, error) {
			return controlplane.AuthConfig{}, nil
		}}},
	} {
		if m, err := NewMember(bad); err == nil {
			_ = m.Close()
			t.Errorf("%s: NewMember succeeded", name)
		}
	}
}

// With a Local Member and MCP enabled, the Home's Origin allowlist is
// required.
func TestNewRequiresMCPOriginsWithALocalMember(t *testing.T) {
	cfg := withTestDefaults(Config{OutputDir: t.TempDir(), Runtime: execplane.RuntimeConfig{Type: RuntimeBaremetal}, MCP: MCPConfig{Enabled: true}})
	if a, err := New(cfg); err == nil {
		_ = a.Close()
		t.Fatal("New accepted mcp.enabled without mcp.allowed_origins")
	}
}

// Serve runs two listeners. The workload listener serves only /store,
// /metrics and /health: /api, the UI and project proxies answer 404 there.
// The control listener has no /store.
func TestWorkloadListenerServesOnlyWorkloadRoutes(t *testing.T) {
	controlAddr, workloadAddr := freeAddr(t), freeAddr(t)
	a := newTestApp(t, Config{
		OutputDir: t.TempDir(),
		Server:    ServerConfig{Addr: controlAddr, MetricsToken: "metrics-secret"},
		Runtime: execplane.RuntimeConfig{
			Type:         RuntimeK8s,
			WorkloadURL:  "http://piper:8080",
			WorkloadAddr: workloadAddr,
			K8s:          execplane.K8sRuntimeConfig{Client: fake.NewSimpleClientset(), Namespaces: []string{"runs"}, PipelineRunnerImage: "piper:test"},
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	serveErr := make(chan error, 1)
	go func() { serveErr <- a.Serve(ctx, ServeOption{}) }()
	t.Cleanup(func() {
		cancel()
		if err := <-serveErr; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	control, workload := "http://"+controlAddr, "http://"+workloadAddr
	waitListening(t, control+"/health", serveErr)
	waitListening(t, workload+"/health", serveErr)

	store := "/store/" + objectkey.Artifact(project.DefaultID, "run-1", "s", "a")
	for _, tc := range []struct {
		base, method, path, token string
		want                      int
	}{
		{workload, http.MethodGet, store, "", http.StatusUnauthorized},
		{workload, http.MethodGet, "/api/projects/" + project.DefaultID, "", http.StatusNotFound},
		{workload, http.MethodGet, "/api/projects", "", http.StatusNotFound},
		{workload, http.MethodGet, "/ui/", "", http.StatusNotFound},
		{workload, http.MethodGet, "/projects/" + project.DefaultID + "/notebooks/nb/proxy/", "", http.StatusNotFound},
		{workload, http.MethodGet, "/metrics", "metrics-secret", http.StatusOK},
		{control, http.MethodGet, store, "", http.StatusNotFound},
		{control, http.MethodPut, store, "", http.StatusNotFound},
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
	t.Fatalf("%s never answered", url)
}
