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
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"

	"github.com/loykin/piper/internal/agentpb"
	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/membertunnel"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/internal/testutil"
	"github.com/loykin/piper/pkg/notebook"
	"github.com/loykin/piper/pkg/pipeline/run"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/security"
	"github.com/loykin/piper/pkg/serving"
	"github.com/loykin/piper/pkg/template"
	"github.com/loykin/piper/pkg/upload"
	"github.com/loykin/piper/pkg/viewer"
)

func TestMemberTunnelProjectAPIRelayEndToEnd(t *testing.T) {
	const projectID = "project-relay"
	memberOutput := t.TempDir()
	memberP := newTestPiper(t, Config{
		OutputDir: memberOutput, ExecutionOnly: true,
		Runtime: RuntimeConfig{Type: RuntimeBaremetal},
	})
	homeP := newTestPiper(t, Config{
		OutputDir: t.TempDir(),
		Runtime:   RuntimeConfig{Type: RuntimeBaremetal},
	})

	tunnelSrv := membertunnel.NewServer(membertunnel.ServerConfig{
		HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"},
	})
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	grpcServer := grpc.NewServer()
	agentpb.RegisterMemberTunnelServiceServer(grpcServer, tunnelSrv)
	go func() { _ = grpcServer.Serve(lis) }()
	t.Cleanup(grpcServer.Stop)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	local := NewLocalMemberClient(memberP)
	client := membertunnel.NewClient(membertunnel.Config{
		HomeURL: "http://" + lis.Addr().String(), HomeID: "home-1", MemberID: "member-1", Token: "secret",
	}, local, local)
	go func() { _ = client.Run(ctx) }()

	var remoteMember memberclient.Client
	var remoteProject projectclient.Client
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if candidate, ok := tunnelSrv.Client("member-1"); ok {
			if projectCandidate, projectOK := candidate.(projectclient.Client); projectOK {
				remoteMember, remoteProject = candidate, projectCandidate
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if remoteProject == nil {
		t.Fatal("remote project client never became available")
	}
	refFor := func(id string) project.ProjectRef {
		return project.ProjectRef{HomeID: "home-1", MemberID: "member-1", ProjectID: id}
	}
	router := homeP.newRouterWithFederation(nil, remoteMember, remoteProject, refFor, acceptRequestedOwner, "")
	if rec := postProject(router, projectID, "member-1"); rec.Code != http.StatusCreated {
		t.Fatalf("POST /projects status = %d: %s", rec.Code, rec.Body.String())
	}
	body := `{"yaml":"apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: tunneled-template\nspec:\n  steps:\n    - name: hello\n      run:\n        command: [\\\"echo\\\", \\\"hello\\\"]\n"}`
	req := httptest.NewRequest(http.MethodPost, "/api/projects/"+projectID+"/pipeline-templates", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "tunneled-template-1")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	retryReq := httptest.NewRequest(http.MethodPost, "/api/projects/"+projectID+"/pipeline-templates", strings.NewReader(body))
	retryReq.Header.Set("Content-Type", "application/json")
	retryReq.Header.Set("Idempotency-Key", "tunneled-template-1")
	retryRec := httptest.NewRecorder()
	router.ServeHTTP(retryRec, retryReq)
	if retryRec.Code != http.StatusCreated || retryRec.Body.String() != rec.Body.String() {
		t.Fatalf("retry status=%d body=%s first=%s", retryRec.Code, retryRec.Body.String(), rec.Body.String())
	}
	memberTemplates, err := memberP.repos.PipelineTemplate.List(context.Background(), projectID, template.Filter{})
	if err != nil || len(memberTemplates) != 1 {
		t.Fatalf("member templates=%+v err=%v", memberTemplates, err)
	}
	homeTemplates, err := homeP.repos.PipelineTemplate.List(context.Background(), projectID, template.Filter{})
	if err != nil || len(homeTemplates) != 0 {
		t.Fatalf("template leaked into Home: templates=%+v err=%v", homeTemplates, err)
	}

	// The artifact route serves only a run of the project (A7).
	if err := memberP.repos.Run.Create(context.Background(), &run.Run{ID: "run-1", ProjectID: projectID, PipelineName: "p", Status: run.StatusSuccess, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	wantArtifact := bytes.Repeat([]byte("federated-artifact-"), 70000)
	artifactKey := objectkey.Artifact(projectID, "run-1", "step-1", "out") + "/result.bin"
	if err := memberP.store.Put(context.Background(), artifactKey, bytes.NewReader(wantArtifact), int64(len(wantArtifact))); err != nil {
		t.Fatal(err)
	}
	artifactReq := httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/runs/run-1/artifacts/step-1/out/result.bin", nil)
	artifactRec := httptest.NewRecorder()
	router.ServeHTTP(artifactRec, artifactReq)
	if artifactRec.Code != http.StatusOK {
		t.Fatalf("artifact status=%d body=%s", artifactRec.Code, artifactRec.Body.String())
	}
	if !bytes.Equal(artifactRec.Body.Bytes(), wantArtifact) {
		t.Fatalf("artifact bytes=%d, want %d", artifactRec.Body.Len(), len(wantArtifact))
	}
}

// TestMemberTunnelSubmitRunEndToEnd proves the minimal federation slice (docs/design/federation.md):
// two independent *Piper processes (a Home and a remote Member, each with
// its own DB) wired over a real loopback gRPC tunnel. A run submitted
// through Home's real HTTP API executes on the Member's own in-process
// baremetal runtime (docs/architecture/execution-model.md) and the result flows back through the
// tunnel to Home's HTTP API — without Home ever touching the Member's
// execution repository directly.
//
// The project is created through the Home's POST /projects, which creates
// the Member's own projects row first (memberclient.Client.CreateProject),
// and the project's first request on the Member is POST /runs: nothing seeds
// the Member's row by hand (problem 4 of
// docs/design/control-execution-split.md, run_submissions' project FK).
func TestMemberTunnelSubmitRunEndToEnd(t *testing.T) {
	const projectID = "proj-1"

	// Member: owns real execution (queue, repos, in-process baremetal
	// runtime backend, docs/architecture/execution-model.md) but exposes no HTTP/UI (docs/design/federation.md).
	memberP, err := New(Config{
		OutputDir:     t.TempDir(),
		ExecutionOnly: true,
		Auth:          AuthConfig{Trusted: true},
		Server:        ServerConfig{AllowInsecureDevKey: true},
		Runtime: RuntimeConfig{
			Type:      RuntimeBaremetal,
			Baremetal: BaremetalRuntimeConfig{Concurrency: 2, MetaDir: t.TempDir()},
		},
	})
	if err != nil {
		t.Fatalf("new member piper: %v", err)
	}
	t.Cleanup(func() { _ = memberP.Close() })

	// Home: owns the tunnel server + the real user-facing HTTP API.
	homeP, err := New(Config{
		OutputDir: t.TempDir(),
		Auth:      AuthConfig{Trusted: true},
		Server:    ServerConfig{AllowInsecureDevKey: true},
		Runtime: RuntimeConfig{
			Type:      RuntimeBaremetal,
			Baremetal: BaremetalRuntimeConfig{Concurrency: 2, MetaDir: t.TempDir()},
		},
	})
	if err != nil {
		t.Fatalf("new home piper: %v", err)
	}
	t.Cleanup(func() { _ = homeP.Close() })

	// Wire the tunnel: Home runs a gRPC MemberTunnelService server, Member
	// dials out to it and enrolls.
	tunnelSrv := membertunnel.NewServer(membertunnel.ServerConfig{
		HomeID: "home-1",
		Tokens: map[string]string{"member-1": "secret"},
	})
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	grpcServer := grpc.NewServer()
	agentpb.RegisterMemberTunnelServiceServer(grpcServer, tunnelSrv)
	go func() { _ = grpcServer.Serve(lis) }()
	t.Cleanup(grpcServer.Stop)

	tunnelCtx, tunnelCancel := context.WithCancel(context.Background())
	t.Cleanup(tunnelCancel)
	tunnelCli := membertunnel.NewClient(membertunnel.Config{
		HomeURL:  "http://" + lis.Addr().String(),
		HomeID:   "home-1",
		MemberID: "member-1",
		Token:    "secret",
	}, NewLocalMemberClient(memberP))
	go func() { _ = tunnelCli.Run(tunnelCtx) }()

	var remoteMember memberclient.Client
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if c, ok := tunnelSrv.Client("member-1"); ok {
			remoteMember = c
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if remoteMember == nil {
		t.Fatal("member never enrolled with home tunnel")
	}

	// Create the project through the Home's project handler.
	refFor := func(id string) project.ProjectRef {
		return project.ProjectRef{HomeID: "home-1", MemberID: "member-1", ProjectID: id}
	}
	homeRouter := homeP.newRouterWithFederation(nil, remoteMember, nil, refFor, acceptRequestedOwner, "")
	if rec := postProject(homeRouter, projectID, "member-1"); rec.Code != http.StatusCreated {
		t.Fatalf("POST /projects status = %d: %s", rec.Code, rec.Body.String())
	}
	if row, err := memberP.repos.Project.Get(context.Background(), projectID); err != nil || row == nil {
		t.Fatalf("Member projects row after create = %v, %v", row, err)
	}
	if entry, err := homeP.control.Directory.Get(context.Background(), projectID); err != nil || entry == nil || entry.OwnerMemberID != "member-1" {
		t.Fatalf("Home directory entry after create = %+v, %v", entry, err)
	}
	if row, err := homeP.repos.Project.Get(context.Background(), projectID); err != nil || row != nil {
		t.Fatalf("Home's own execution row for a remote project = %+v, %v; want none", row, err)
	}

	// A minimal Home-side router for just /runs, wired to the RemoteMemberClient.
	gin.SetMode(gin.TestMode)
	router := gin.New()
	runHandler := run.NewHandler(run.HandlerDeps{
		Member: remoteMember,
		ProjectRef: func(id string) project.ProjectRef {
			return project.ProjectRef{HomeID: "home-1", MemberID: "member-1", ProjectID: id}
		},
	})
	runHandler.RegisterRoutes(router.Group("/projects/:project_id",
		project.Require(homeP.control.Directory, nil, security.ProjectRoleViewer)))
	homeSrv := testutil.NewIPv4Server(t, router)

	// Submit a run through Home's real HTTP API.
	yaml := `
apiVersion: piper/v1
kind: Pipeline
metadata:
  name: member-tunnel-e2e
spec:
  steps:
    - name: hello
      run:
        command: ["echo", "hello-from-member-tunnel"]
`
	body, _ := json.Marshal(map[string]any{"yaml": yaml})
	resp, err := http.Post(homeSrv.URL+"/projects/"+projectID+"/runs", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST /runs status = %d: %s", resp.StatusCode, b)
	}
	var submitResp struct {
		RunID string `json:"run_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&submitResp); err != nil {
		t.Fatal(err)
	}
	if submitResp.RunID == "" {
		t.Fatal("empty run_id")
	}

	// Poll Home's HTTP API — routed through the tunnel to the Member — until
	// the run completes on the Member side.
	var status string
	deadline = time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(homeSrv.URL + "/projects/" + projectID + "/runs/" + submitResp.RunID)
		if err == nil {
			var got struct {
				Run struct {
					Status string `json:"status"`
				} `json:"run"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&got)
			resp.Body.Close()
			status = got.Run.Status
			if status == run.StatusSuccess || status == run.StatusFailed {
				break
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	if status != run.StatusSuccess {
		t.Fatalf("run status via home = %q, want success", status)
	}

	// Confirm the run actually executed on the Member's own repos — Home
	// never wrote to them directly, only through the tunnel.
	memberRun, err := memberP.repos.Run.Get(context.Background(), projectID, submitResp.RunID)
	if err != nil || memberRun == nil {
		t.Fatalf("run not found in member's own repository: %v", err)
	}
	if memberRun.Status != run.StatusSuccess {
		t.Fatalf("member-side run status = %q, want success", memberRun.Status)
	}

	// And Home's own repos were never touched for this run's execution state.
	if homeRun, _ := homeP.repos.Run.Get(context.Background(), projectID, submitResp.RunID); homeRun != nil {
		t.Fatal("run leaked into home's own repository; Home must only reach it through the tunnel")
	}
}

// TestMemberTunnelCancelRunEndToEnd proves a second Run-domain mutation
// (not just submit) round-trips through the tunnel correctly.
func TestMemberTunnelCancelRunEndToEnd(t *testing.T) {
	const projectID = "proj-1"

	memberP, err := New(Config{
		OutputDir:     t.TempDir(),
		ExecutionOnly: true,
		Auth:          AuthConfig{Trusted: true},
		Server:        ServerConfig{AllowInsecureDevKey: true},
		Runtime: RuntimeConfig{
			Type:      RuntimeBaremetal,
			Baremetal: BaremetalRuntimeConfig{Concurrency: 2, MetaDir: t.TempDir()},
		},
	})
	if err != nil {
		t.Fatalf("new member piper: %v", err)
	}
	t.Cleanup(func() { _ = memberP.Close() })

	homeP, err := New(Config{
		OutputDir: t.TempDir(),
		Auth:      AuthConfig{Trusted: true},
		Server:    ServerConfig{AllowInsecureDevKey: true},
		Runtime: RuntimeConfig{
			Type:      RuntimeBaremetal,
			Baremetal: BaremetalRuntimeConfig{Concurrency: 2, MetaDir: t.TempDir()},
		},
	})
	if err != nil {
		t.Fatalf("new home piper: %v", err)
	}
	t.Cleanup(func() { _ = homeP.Close() })

	tunnelSrv := membertunnel.NewServer(membertunnel.ServerConfig{
		HomeID: "home-1",
		Tokens: map[string]string{"member-1": "secret"},
	})
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	grpcServer := grpc.NewServer()
	agentpb.RegisterMemberTunnelServiceServer(grpcServer, tunnelSrv)
	go func() { _ = grpcServer.Serve(lis) }()
	t.Cleanup(grpcServer.Stop)

	tunnelCtx, tunnelCancel := context.WithCancel(context.Background())
	t.Cleanup(tunnelCancel)
	tunnelCli := membertunnel.NewClient(membertunnel.Config{
		HomeURL:  "http://" + lis.Addr().String(),
		HomeID:   "home-1",
		MemberID: "member-1",
		Token:    "secret",
	}, NewLocalMemberClient(memberP))
	go func() { _ = tunnelCli.Run(tunnelCtx) }()

	var remoteMember memberclient.Client
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if c, ok := tunnelSrv.Client("member-1"); ok {
			remoteMember = c
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if remoteMember == nil {
		t.Fatal("member never enrolled with home tunnel")
	}
	homeRouter := homeP.newRouterWithFederation(nil, remoteMember, nil, func(id string) project.ProjectRef {
		return project.ProjectRef{HomeID: "home-1", MemberID: "member-1", ProjectID: id}
	}, acceptRequestedOwner, "")
	if rec := postProject(homeRouter, projectID, "member-1"); rec.Code != http.StatusCreated {
		t.Fatalf("POST /projects status = %d: %s", rec.Code, rec.Body.String())
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	run.NewHandler(run.HandlerDeps{
		Member: remoteMember,
		ProjectRef: func(id string) project.ProjectRef {
			return project.ProjectRef{HomeID: "home-1", MemberID: "member-1", ProjectID: id}
		},
	}).RegisterRoutes(router.Group("/projects/:project_id",
		project.Require(homeP.control.Directory, nil, security.ProjectRoleViewer)))
	homeSrv := testutil.NewIPv4Server(t, router)

	yaml := `
apiVersion: piper/v1
kind: Pipeline
metadata:
  name: member-tunnel-cancel
spec:
  steps:
    - name: slow
      run:
        command: ["sleep", "60"]
`
	body, _ := json.Marshal(map[string]any{"yaml": yaml})
	resp, err := http.Post(homeSrv.URL+"/projects/"+projectID+"/runs", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var submitResp struct {
		RunID string `json:"run_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&submitResp); err != nil {
		t.Fatal(err)
	}

	// Wait until the member actually started the step before cancelling.
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r, _ := memberP.repos.Run.Get(context.Background(), projectID, submitResp.RunID)
		if r != nil && r.Status == run.StatusRunning {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	cancelResp, err := http.Post(homeSrv.URL+"/projects/"+projectID+"/runs/"+submitResp.RunID+"/cancel", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cancelResp.Body.Close()
	if cancelResp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(cancelResp.Body)
		t.Fatalf("POST /cancel status = %d: %s", cancelResp.StatusCode, b)
	}

	deadline = time.Now().Add(10 * time.Second)
	var memberRun *run.Run
	for time.Now().Before(deadline) {
		memberRun, _ = memberP.repos.Run.Get(context.Background(), projectID, submitResp.RunID)
		if memberRun != nil && memberRun.Status == run.StatusCanceled {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if memberRun == nil || memberRun.Status != run.StatusCanceled {
		got := "<nil>"
		if memberRun != nil {
			got = memberRun.Status
		}
		t.Fatalf("member-side run status = %q, want canceled", got)
	}
}

// TestMemberTunnelDeleteProjectEndToEnd: creating a project owned by a
// remote Member writes its projects row on the Member, then the Home's
// directory entry (503 and nothing written when the owner is not connected);
// deleting it runs the whole project delete on that Member
// (memberclient.Client.DeleteProject over the tunnel): its rows, its own
// projects row and its projects/<p>/ objects are gone, and the Home deletes
// its directory row. A project whose owner is not connected answers 503 and
// the Home keeps its row.
func TestMemberTunnelDeleteProjectEndToEnd(t *testing.T) {
	const projectID, unreachableID = "proj-remote", "proj-unreachable"
	ctx := context.Background()
	memberP := newTestPiper(t, Config{
		OutputDir: t.TempDir(), ExecutionOnly: true,
		Runtime: RuntimeConfig{Type: RuntimeBaremetal},
	})
	homeP := newTestPiper(t, Config{
		OutputDir: t.TempDir(),
		Runtime:   RuntimeConfig{Type: RuntimeBaremetal},
	})
	tunnelSrv := membertunnel.NewServer(membertunnel.ServerConfig{
		HomeID: "home-1", Tokens: map[string]string{"member-1": "secret", "member-2": "other"},
	})
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	grpcServer := grpc.NewServer()
	agentpb.RegisterMemberTunnelServiceServer(grpcServer, tunnelSrv)
	go func() { _ = grpcServer.Serve(lis) }()
	t.Cleanup(grpcServer.Stop)

	runCtx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	local := NewLocalMemberClient(memberP)
	client := membertunnel.NewClient(membertunnel.Config{
		HomeURL: "http://" + lis.Addr().String(), HomeID: "home-1", MemberID: "member-1", Token: "secret",
	}, local, local)
	go func() { _ = client.Run(runCtx) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := tunnelSrv.Client("member-1"); ok {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, ok := tunnelSrv.Client("member-1"); !ok {
		t.Fatal("member-1 never connected")
	}

	// The Home's composition: the same owner routing as runHomeMode.
	homeLocal := NewLocalMemberClient(homeP)
	member := &memberclient.RoutingClient{Resolve: func(ref project.ProjectRef) (memberclient.Client, error) {
		if ref.MemberID == project.LocalMemberID {
			return homeLocal, nil
		}
		if remote, ok := tunnelSrv.Client(ref.MemberID); ok {
			return remote, nil
		}
		return nil, fmt.Errorf("%w: member %q", memberclient.ErrMemberUnavailable, ref.MemberID)
	}}
	refFor := func(id string) project.ProjectRef {
		return project.ProjectRef{HomeID: "home-1", MemberID: project.LocalMemberID, ProjectID: id}
	}
	router := homeP.newRouterWithFederation(nil, member, homeLocal, refFor, acceptRequestedOwner, "")

	// Create through the Home: the owner's projects row first, then the
	// directory entry. An owner that is not connected answers 503 and the
	// Home writes nothing.
	if rec := postProject(router, projectID, "member-1"); rec.Code != http.StatusCreated {
		t.Fatalf("POST /projects status = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := postProject(router, unreachableID, "member-2"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("POST /projects with an unreachable owner: status = %d: %s", rec.Code, rec.Body.String())
	}
	if entry, err := homeP.control.Directory.Get(ctx, unreachableID); err != nil || entry != nil {
		t.Fatalf("Home directory entry after the 503 create = %+v, %v; want none", entry, err)
	}
	// A project whose owner went offline after it was created.
	if err := homeP.control.Directory.Create(ctx, &project.Project{ID: unreachableID, Name: unreachableID, OwnerMemberID: "member-2"}); err != nil {
		t.Fatal(err)
	}

	// The Member's own state for the project: one row of each kind, plus
	// objects under projects/<p>/.
	now := time.Now().UTC()
	if err := memberP.repos.Run.Create(ctx, &run.Run{ID: "run-1", ProjectID: projectID, PipelineName: "p", Status: run.StatusSuccess, StartedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := memberP.repos.Notebook.Create(ctx, &notebook.NotebookServer{ProjectID: projectID, Name: "nb", Status: notebook.StatusStopped, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := memberP.repos.Serving.Create(ctx, &serving.Service{ProjectID: projectID, Name: "svc", RunID: "run-1", Artifact: "model", Status: serving.StatusStopped, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	exp := now.Add(time.Hour)
	if err := memberP.repos.Viewer.Create(ctx, &viewer.Viewer{ID: "viewer-1", ProjectID: projectID, Type: "html", RunID: "run-1", StepName: "train", Artifact: "report",
		Status: viewer.StatusRunning, WorkDir: t.TempDir(), CreatedAt: now, UpdatedAt: now, ExpiresAt: &exp}); err != nil {
		t.Fatal(err)
	}
	if err := memberP.repos.Upload.Create(ctx, &upload.Upload{ProjectID: projectID, ID: "up-1", Name: "model", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{objectkey.Artifact(projectID, "run-1", "train", "model") + "/w.bin", objectkey.Upload(projectID, "up-1") + "w.bin"} {
		if err := memberP.store.Put(ctx, key, strings.NewReader("x"), -1); err != nil {
			t.Fatal(err)
		}
	}

	// Owner not connected → 503, nothing deleted on the Home.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/projects/"+unreachableID, nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unreachable delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got, err := homeP.control.Directory.Get(ctx, unreachableID); err != nil || got == nil {
		t.Fatalf("Home directory row of %s after 503 = %v, %v", unreachableID, got, err)
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/projects/"+projectID, nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status=%d body=%s", rec.Code, rec.Body.String())
	}

	if got, err := homeP.control.Directory.Get(ctx, projectID); err != nil || got != nil {
		t.Fatalf("Home directory row after delete = %v, %v", got, err)
	}
	memberProject, _ := memberP.repos.Project.Get(ctx, projectID)
	r, _ := memberP.repos.Run.Get(ctx, projectID, "run-1")
	nb, _ := memberP.repos.Notebook.Get(ctx, projectID, "nb")
	svc, _ := memberP.repos.Serving.Get(ctx, projectID, "svc")
	v, _ := memberP.repos.Viewer.Get(ctx, projectID, "viewer-1")
	up, _ := memberP.repos.Upload.GetByName(ctx, projectID, "model")
	for name, present := range map[string]bool{
		"project": memberProject != nil, "run": r != nil, "notebook": nb != nil,
		"service": svc != nil, "viewer": v != nil, "upload": up != nil,
	} {
		if present {
			t.Errorf("Member %s row survived the delete", name)
		}
	}
	objs, err := memberP.store.List(ctx, objectkey.Project(projectID), "")
	if err != nil || len(objs) != 0 {
		t.Fatalf("Member objects under %s = %v, %v", objectkey.Project(projectID), objs, err)
	}
}

// acceptRequestedOwner is the Home's owner resolver for these tests: the
// requested owner_member_id is the owner.
func acceptRequestedOwner(_, requested string) (string, error) { return requested, nil }
