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
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"

	"github.com/loykin/piper/internal/agentpb"
	"github.com/loykin/piper/internal/controlplane"
	"github.com/loykin/piper/internal/execplane"
	"github.com/loykin/piper/internal/membertunnel"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/testutil"
)

// TestE2E_ControlPlaneOnlyHomeWithMember runs a Home without a runtime (no
// Local Member) and one remote Member over the real gRPC tunnel, each with
// its own databases, as `piper server` does in home and member mode. Through
// the Home's real control listener it creates a project on the Member,
// submits a run that executes on the Member's baremetal runtime, reads the
// Member's system settings, and checks that a create without an owner
// answers 400.
func TestE2E_ControlPlaneOnlyHomeWithMember(t *testing.T) {
	const (
		homeID    = "home-1"
		memberID  = "member-1"
		token     = "enrollment-secret"
		projectID = "remote-project"
	)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	// Member: execution plane only.
	memberCfg := withTestDefaults(Config{
		OutputDir: t.TempDir(),
		Runtime: execplane.RuntimeConfig{
			Type:      RuntimeBaremetal,
			Baremetal: execplane.BaremetalRuntimeConfig{Concurrency: 2, MetaDir: t.TempDir()},
		},
	})
	memberCfg.Auth = controlplane.AuthConfig{}
	member, err := NewMember(memberCfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = member.Close() })

	// Home: control plane only, with the Member tunnel server.
	controlAddr := fmt.Sprintf("127.0.0.1:%d", testutil.FreePort(t))
	home := newTestApp(t, Config{OutputDir: t.TempDir(), Server: ServerConfig{Addr: controlAddr}})
	if home.HasLocalMember() {
		t.Fatal("a Home without runtime.type has a Local Member")
	}
	if err := home.SyncFederationMembers(ctx, homeID, []string{memberID}); err != nil {
		t.Fatal(err)
	}
	tunnel := membertunnel.NewServer(membertunnel.ServerConfig{
		HomeID: homeID,
		Tokens: map[string]string{memberID: token},
		OnConnectionChanged: func(ctx context.Context, homeID, memberID string, connected bool) error {
			return home.RecordFederationMemberConnection(ctx, homeID, memberID, connected)
		},
	})
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	// Zero config: the Home's generated tunnel certificate, and a Member
	// without home.ca_file.
	certificate, _, err := membertunnel.LoadOrCreateCertificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	grpcServer := grpc.NewServer(membertunnel.ServerOptions(certificate)...)
	agentpb.RegisterMemberTunnelServiceServer(grpcServer, tunnel)
	go func() { _ = grpcServer.Serve(lis) }()
	t.Cleanup(grpcServer.Stop)

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- home.Serve(ctx, ServeOption{
			HomeID:        homeID,
			RemoteMembers: tunnel,
			ProjectOwner:  controlplane.DefaultOwner(false, map[string]bool{memberID: true}),
		})
	}()
	base := "http://" + controlAddr
	waitListening(t, base+"/health", serveErr)

	do := func(method, path, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(method, base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out)
	}
	// connection reads the Member's connection state and checks its runtime in the members API.
	connection := func() string {
		t.Helper()
		code, body := do(http.MethodGet, "/api/system/federation/members", "")
		var members []struct {
			ID             string     `json:"id"`
			Connection     string     `json:"connection"`
			Runtime        string     `json:"runtime"`
			ConnectedAt    *time.Time `json:"connected_at"`
			DisconnectedAt *time.Time `json:"disconnected_at"`
		}
		if err := json.Unmarshal([]byte(body), &members); code != http.StatusOK || err != nil || len(members) != 1 || members[0].ID != memberID {
			t.Fatalf("GET members = %d: %s (%v)", code, body, err)
		}
		m := members[0]
		switch {
		case m.Connection == "connected" && m.Runtime == RuntimeBaremetal && m.ConnectedAt != nil && m.DisconnectedAt == nil,
			m.Connection == "disconnected" && m.Runtime == RuntimeBaremetal && m.ConnectedAt != nil && m.DisconnectedAt != nil,
			m.Connection == "never_connected" && m.Runtime == "" && m.ConnectedAt == nil && m.DisconnectedAt == nil:
			return m.Connection
		}
		t.Fatalf("inconsistent connection state: %s", body)
		return ""
	}
	if got := connection(); got != "never_connected" {
		t.Fatalf("before enrollment the Member is %q, want never_connected", got)
	}

	memberCtx, stopMember := context.WithCancel(ctx)
	defer stopMember()
	go func() {
		_ = member.RunMemberTunnel(memberCtx, membertunnel.Config{HomeURL: "https://" + lis.Addr().String(), HomeID: homeID, MemberID: memberID, Token: token})
	}()
	waitConnection := func(want string) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if connection() == want {
				return
			}
		}
		t.Fatalf("the Member never became %s", want)
	}
	waitConnection("connected")

	// The directory starts empty: no default project without a Local Member.
	if code, body := do(http.MethodGet, "/api/projects", ""); code != http.StatusOK || strings.TrimSpace(body) != "[]" {
		t.Fatalf("GET /api/projects = %d: %s, want an empty directory", code, body)
	}
	if code, body := do(http.MethodPost, "/api/projects", `{"id":"no-owner","name":"no-owner"}`); code != http.StatusBadRequest ||
		!strings.Contains(body, "owner_member_id is required: this Home has no Local Member") {
		t.Fatalf("create without owner = %d: %s, want 400", code, body)
	}
	if code, body := do(http.MethodPost, "/api/projects", `{"id":"`+projectID+`","name":"Remote","owner_member_id":"`+memberID+`"}`); code != http.StatusCreated {
		t.Fatalf("create on the Member = %d: %s", code, body)
	}

	// A run submitted through the Home executes on the Member.
	yaml := "apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: control-only-home\nspec:\n  steps:\n    - name: hello\n      run:\n        command: [\"echo\", \"hello-from-member\"]\n"
	payload, _ := json.Marshal(map[string]any{"yaml": yaml})
	code, body := do(http.MethodPost, "/api/projects/"+projectID+"/runs", string(payload))
	if code != http.StatusCreated {
		t.Fatalf("POST /runs = %d: %s", code, body)
	}
	var submitted struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal([]byte(body), &submitted); err != nil || submitted.RunID == "" {
		t.Fatalf("submit response %s: %v", body, err)
	}
	var status string
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		_, body := do(http.MethodGet, "/api/projects/"+projectID+"/runs/"+submitted.RunID, "")
		var got struct {
			Run struct {
				Status string `json:"status"`
			} `json:"run"`
		}
		_ = json.NewDecoder(bytes.NewReader([]byte(body))).Decode(&got)
		if status = got.Run.Status; status == run.StatusSuccess || status == run.StatusFailed {
			break
		}
	}
	if status != run.StatusSuccess {
		t.Fatalf("run status through the Home = %q, want success", status)
	}

	// The owning Member's settings, relayed for the project; its backends,
	// relayed with a system delegation.
	code, body = do(http.MethodGet, "/api/projects/"+projectID+"/system-settings", "")
	if code != http.StatusOK || !strings.Contains(body, `"runtime"`) || !strings.Contains(body, `"integrations"`) {
		t.Fatalf("Member settings for the project = %d: %s", code, body)
	}
	code, body = do(http.MethodGet, "/api/system/federation/members/"+memberID+"/backends", "")
	if code != http.StatusOK || !strings.Contains(body, `"artifact_store"`) || !strings.Contains(body, `"state":"healthy"`) {
		t.Fatalf("Member backends = %d: %s", code, body)
	}
	if code, body := do(http.MethodGet, "/api/system/federation/members/member-local/backends", ""); code != http.StatusNotFound {
		t.Fatalf("member-local backends on a Home without one = %d: %s, want 404", code, body)
	}

	// A stopped Member is disconnected, and its system routes answer 503.
	stopMember()
	waitConnection("disconnected")
	if code, body := do(http.MethodGet, "/api/system/federation/members/"+memberID+"/backends", ""); code != http.StatusServiceUnavailable {
		t.Fatalf("backends of a disconnected Member = %d: %s, want 503", code, body)
	}
}
