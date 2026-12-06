//go:build e2e

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"

	"github.com/loykin/piper/internal/agentpb"
	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/membertunnel"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/pkg/pipeline/run"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/storage"
)

// TestE2E_HomeWithDockerMemberWorkloadListener is the federation topology of
// docs/design/project-isolation.md §8 with a docker Member: a Home
// (baremetal, no project of its own here) and a Member running the docker
// runtime, wired over a real gRPC tunnel. A run submitted through the Home's
// HTTP API executes in containers on the Member, which reach the Member's
// own store through the Member's own workload listener (ServeWorkload) at
// its runtime.workload_url, with project tokens from its own workload_key:
// one step writes an artifact through /store and the next reads it back.
// The Member's /store answers 401 without a token and 403 with another
// project's token; /metrics takes only the Member's metrics token.
//
// Needs a Docker daemon and PIPER_PIPELINE_DOCKER_E2E_IMAGE (a shell image,
// e.g. alpine:3.20); the agent binary is found as for the docker runtime
// (PIPER_DOCKER_AGENT_BINARY or bin/piper-<arch>). Containers reach the
// Member through host.docker.internal, or PIPER_GOLDEN_DOCKER_HOST on a
// Linux daemon (the bridge gateway), as in the golden docker test.
func TestE2E_HomeWithDockerMemberWorkloadListener(t *testing.T) {
	image := os.Getenv("PIPER_PIPELINE_DOCKER_E2E_IMAGE")
	if image == "" {
		t.Skip("set PIPER_PIPELINE_DOCKER_E2E_IMAGE to run the Home + docker Member e2e")
	}
	host := os.Getenv("PIPER_GOLDEN_DOCKER_HOST")
	if host == "" {
		host = "host.docker.internal"
	}
	const projectID = "proj-member-docker"
	const otherProjectID = "proj-member-other"

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	// Member: docker runtime, its own store, key and workload listener.
	memberP := newTestPiper(t, Config{
		OutputDir: t.TempDir(), DBPath: filepath.Join(t.TempDir(), "member.db"),
		Server: ServerConfig{
			WorkloadKey:  "member-workload-key",
			MetricsToken: "member-metrics-token",
		},
		Runtime: RuntimeConfig{
			Type:         RuntimeDocker,
			WorkloadAddr: fmt.Sprintf(":%d", port),
			WorkloadURL:  fmt.Sprintf("http://%s:%d", host, port),
			Docker:       DockerRuntimeConfig{Concurrency: 2},
		},
	})
	for _, id := range []string{projectID, otherProjectID} {
		if err := memberP.repos.Project.Create(context.Background(), &project.Project{ID: id, Name: id}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	serveErr := make(chan error, 1)
	go func() { serveErr <- memberP.ServeWorkload(ctx) }()
	memberURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	waitHealthy(t, memberURL+"/health", serveErr)

	// Home: baremetal, owns the tunnel and the user API; the project is
	// owned by the Member.
	homeP := newTestPiper(t, Config{
		OutputDir: t.TempDir(), DBPath: filepath.Join(t.TempDir(), "home.db"),
		Runtime: RuntimeConfig{Type: RuntimeBaremetal},
	})
	if err := homeP.repos.Project.Create(context.Background(), &project.Project{ID: projectID, Name: projectID, OwnerMemberID: "member-1"}); err != nil {
		t.Fatal(err)
	}
	tunnelSrv := membertunnel.NewServer(membertunnel.ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"}})
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	grpcServer := grpc.NewServer()
	agentpb.RegisterMemberTunnelServiceServer(grpcServer, tunnelSrv)
	go func() { _ = grpcServer.Serve(lis) }()
	t.Cleanup(grpcServer.Stop)
	local := NewLocalMemberClient(memberP)
	tunnel := membertunnel.NewClient(membertunnel.Config{
		HomeURL: "http://" + lis.Addr().String(), HomeID: "home-1", MemberID: "member-1", Token: "secret",
	}, local, local)
	go func() { _ = tunnel.Run(ctx) }()

	var remoteMember memberclient.Client
	var remoteProject projectclient.Client
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && remoteProject == nil {
		if c, ok := tunnelSrv.Client("member-1"); ok {
			if pc, ok := c.(projectclient.Client); ok {
				remoteMember, remoteProject = c, pc
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if remoteProject == nil {
		t.Fatal("member never enrolled with the home tunnel")
	}
	router := homeP.newRouterWithFederation(nil, remoteMember, remoteProject, func(id string) project.ProjectRef {
		return project.ProjectRef{HomeID: "home-1", MemberID: "member-1", ProjectID: id}
	}, nil, "")

	pipelineYAML := `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: member-store
spec:
  defaults:
    driver:
      placement:
        runtime: docker
      docker:
        image: ` + image + `
  steps:
    - name: produce
      run:
        command: ["sh", "-c", "echo member-store-bytes > $PIPER_OUTPUT_DIR/data.txt"]
      outputs:
        - name: data
          path: data.txt
    - name: consume
      depends_on: [produce]
      inputs:
        - name: data
          from: produce/data
      run:
        command: ["sh", "-c", "cat $PIPER_INPUT_DIR/data/data.txt > $PIPER_OUTPUT_DIR/out.txt"]
      outputs:
        - name: result
          path: out.txt
`
	body, _ := json.Marshal(map[string]any{"yaml": pipelineYAML})
	req := httptest.NewRequest(http.MethodPost, "/api/projects/"+projectID+"/runs", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("submit run = %d %s", rec.Code, rec.Body.String())
	}
	var submitted struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &submitted); err != nil || submitted.RunID == "" {
		t.Fatalf("submit response %s: %v", rec.Body.String(), err)
	}

	var status string
	deadline = time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/runs/"+submitted.RunID, nil))
		var got struct {
			Run struct {
				Status string `json:"status"`
			} `json:"run"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		status = got.Run.Status
		if status == run.StatusSuccess || status == run.StatusFailed {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if status != run.StatusSuccess {
		steps, _ := memberP.repos.Step.List(context.Background(), projectID, submitted.RunID)
		for _, s := range steps {
			t.Logf("step %s: %s %s", s.StepName, s.Status, s.Error)
		}
		t.Fatalf("run status via the Home = %q, want success", status)
	}

	// The consumer read the producer's artifact through the Member's /store
	// and wrote its own there: both are in the Member's store, none in the
	// Home's.
	resultKey := objectkey.Artifact(projectID, submitted.RunID, "consume", "result") + "/out.txt"
	if got := readObject(t, memberP.store, resultKey); strings.TrimSpace(got) != "member-store-bytes" {
		t.Fatalf("consume output in the Member's store = %q", got)
	}
	if objs, err := homeP.store.List(context.Background(), objectkey.Project(projectID), ""); err != nil || len(objs) != 0 {
		t.Fatalf("Home store holds %+v (%v), want nothing", objs, err)
	}

	// The Member's /store is scoped to the token's project.
	dataKey := objectkey.Artifact(projectID, submitted.RunID, "produce", "data") + "/data.txt"
	own, err := memberP.access.Token(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	other, err := memberP.access.Token(context.Background(), otherProjectID)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, token string
		want        int
	}{
		{"no token", "", http.StatusUnauthorized},
		{"another project's token", other, http.StatusForbidden},
		{"the project's token", own, http.StatusOK},
	} {
		if got := getStatus(t, memberURL+"/store/"+dataKey, tc.token); got != tc.want {
			t.Fatalf("Member /store with %s = %d, want %d", tc.name, got, tc.want)
		}
	}
	if got := getStatus(t, memberURL+"/store/?list=1&prefix="+objectkey.Project(projectID), other); got != http.StatusForbidden {
		t.Fatalf("Member /store list with another project's token = %d, want 403", got)
	}
	// /metrics takes only the Member's metrics token; a project token is not it.
	for token, want := range map[string]int{"": http.StatusUnauthorized, own: http.StatusUnauthorized, "member-metrics-token": http.StatusOK} {
		if got := getStatus(t, memberURL+"/metrics", token); got != want {
			t.Fatalf("Member /metrics with %q = %d, want %d", token, got, want)
		}
	}
	// The listener has no user API.
	if got := getStatus(t, memberURL+"/api/projects", ""); got != http.StatusNotFound {
		t.Fatalf("Member /api/projects = %d, want 404", got)
	}
}

func waitHealthy(t *testing.T, url string, serveErr <-chan error) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-serveErr:
			t.Fatalf("workload listener stopped: %v", err)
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

func getStatus(t *testing.T, url, token string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode
}

func readObject(t *testing.T, st storage.Store, key string) string {
	t.Helper()
	rc, err := st.Get(context.Background(), key)
	if err != nil {
		t.Fatalf("get %s: %v", key, err)
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
