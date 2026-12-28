package execplane

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/internal/security"
)

const recordedRunBody = `{"yaml":"apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: once\nspec:\n  steps:\n    - name: hello\n      run:\n        command: [\"true\"]\n"}`

// TestRefusedMutationsLeaveNoRecord walks every mutation of the Member
// project router. A caller one role below the route's declared role gets 403
// and leaves no idempotency record; the same key then works for a caller at
// the role, whose request is recorded. Only uploads, files and MCP are unrecorded.
func TestRefusedMutationsLeaveNoRecord(t *testing.T) {
	member := newTestPiper(t, Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{Type: RuntimeBaremetal}})
	if err := member.CreateProject(context.Background(), "project-1"); err != nil {
		t.Fatal(err)
	}
	records := func(key string) (n int) {
		if err := member.repos.DB().QueryRow(`SELECT COUNT(*) FROM project_mutations WHERE idempotency_key=?`, key).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	declared, browserRoutes := declaredProjectRoles(t)
	checked := 0
	for _, route := range member.newMemberProjectRouter().(*gin.Engine).Routes() {
		if route.Method == http.MethodGet || route.Method == http.MethodHead || !strings.HasPrefix(route.Path, "/api/projects/") {
			continue
		}
		name := route.Method + " " + route.Path
		role, ok := declared[name]
		if !ok {
			role, ok = browserRoutes[route.Path]
		}
		if !ok {
			t.Errorf("%s declares no role", name)
			continue
		}
		send := func(actorID string, role security.ProjectRole) *httptest.ResponseRecorder {
			req := httptest.NewRequest(route.Method, fillUnknownIDs(route.Path, "project-1"), strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set(projectclient.IdempotencyKeyHeader, name)
			return memberRequestAs(t, member, actorID, role, req)
		}
		if rec := send("refused", role-1); rec.Code != http.StatusForbidden {
			t.Errorf("%s below its role answered %d, want 403", name, rec.Code)
		}
		if n := records(name); n != 0 {
			t.Errorf("%s: the refused request left %d records", name, n)
		}
		if rec := send("allowed", role); rec.Code == http.StatusForbidden || rec.Code == http.StatusConflict {
			t.Errorf("%s at its role answered %d after the refusal: %s", name, rec.Code, rec.Body.String())
		}
		want := 1
		if strings.Contains(route.Path, "/uploads") || strings.Contains(route.Path, "/files/*path") || strings.HasSuffix(route.Path, "/mcp") {
			want = 0
		}
		if n := records(name); n != want {
			t.Errorf("%s: the allowed request left %d records, want %d", name, n, want)
		}
		checked += want
	}
	if checked == 0 {
		t.Fatal("no recorded mutation was checked")
	}
	t.Logf("recorded mutations checked: %d", checked)
}

// TestRoleChangeAppliesToARetry: a retry is authorized like a first request.
// A member lowered to viewer gets 403 under the key of their earlier run,
// not its stored answer; raised again, the key that was refused starts a
// run and the first key replays the first one.
func TestRoleChangeAppliesToARetry(t *testing.T) {
	home := newAgentHome(t)
	userID, session := agentUser(t, home.provider, "alice", false, map[string]security.ProjectRole{"p1": security.ProjectRoleMember})
	submit := func(key string) (int, string) {
		rec := serveBearer(home.engine, http.MethodPost, "/api/projects/p1/runs", session, recordedRunBody, map[string]string{projectclient.IdempotencyKeyHeader: key})
		var created run.RunCreatedResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &created)
		return rec.Code, created.RunID
	}
	setRole := func(role security.ProjectRole) {
		if err := home.provider.UpdateMember(context.Background(), &security.ProjectMember{ProjectID: "p1", UserID: userID, Role: role.String()}); err != nil {
			t.Fatal(err)
		}
	}
	status, first := submit("key-1")
	if status != http.StatusCreated || first == "" {
		t.Fatalf("submit as member: status=%d run=%q", status, first)
	}
	setRole(security.ProjectRoleViewer)
	if status, runID := submit("key-1"); status != http.StatusForbidden || runID != "" {
		t.Fatalf("retry after the demotion: status=%d run=%q, want 403", status, runID)
	}
	if status, _ := submit("key-2"); status != http.StatusForbidden {
		t.Fatalf("submit as viewer: status=%d, want 403", status)
	}
	setRole(security.ProjectRoleMember)
	if status, runID := submit("key-2"); status != http.StatusCreated || runID == "" || runID == first {
		t.Fatalf("the refused key after the promotion: status=%d run=%q, want a new run", status, runID)
	}
	if status, runID := submit("key-1"); status != http.StatusCreated || runID != first {
		t.Fatalf("the first key after the promotion: status=%d run=%q, want %q", status, runID, first)
	}
}

// heldMutations stops each claimed mutation right after its claim until
// release is closed. claimed hands out the context the mutation runs under.
type heldMutations struct {
	projectclient.MutationRepository
	claimed chan context.Context
	release chan struct{}
}

func (h *heldMutations) Claim(ctx context.Context, m *projectclient.Mutation) (*projectclient.Mutation, bool, error) {
	stored, claimed, err := h.MutationRepository.Claim(ctx, m)
	if claimed {
		h.claimed <- ctx
		<-h.release
	}
	return stored, claimed, err
}

// TestMutationOutlivesItsCaller: a client that disconnects after its POST
// /runs was claimed does not cancel it, on a Local or a remote owner. The
// retry replays the created run, and there is only one.
func TestMutationOutlivesItsCaller(t *testing.T) {
	const projectID = "project-1"
	held := map[*App]*heldMutations{}
	hold := func(member *App) {
		h := &heldMutations{MutationRepository: member.repos.ProjectMutation, claimed: make(chan context.Context, 1), release: make(chan struct{})}
		member.repos.ProjectMutation = h
		held[member] = h
	}
	for _, owner := range relayOwners(t, projectID, hold) {
		t.Run(owner.name, func(t *testing.T) {
			srv := httptest.NewServer(owner.router)
			defer srv.Close()
			post := func(ctx context.Context) (int, string, error) {
				req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/api/projects/"+projectID+"/runs", strings.NewReader(recordedRunBody))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set(projectclient.IdempotencyKeyHeader, "run-key")
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					return 0, "", err
				}
				defer func() { _ = resp.Body.Close() }()
				body, _ := io.ReadAll(resp.Body)
				return resp.StatusCode, string(body), nil
			}

			h := held[owner.member]
			clientCtx, disconnect := context.WithCancel(context.Background())
			defer disconnect()
			gone := make(chan error, 1)
			go func() {
				_, _, err := post(clientCtx)
				gone <- err
			}()
			select {
			case <-h.claimed:
			case <-time.After(5 * time.Second):
				t.Fatal("the request was never claimed")
			}
			disconnect()
			if err := <-gone; err == nil {
				t.Fatal("the client got an answer before it disconnected")
			}
			// Time for the disconnect to reach the owner before its
			// handler goes on.
			time.Sleep(300 * time.Millisecond)
			close(h.release)

			var status int
			var body string
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				var err error
				if status, body, err = post(context.Background()); err != nil {
					t.Fatal(err)
				}
				if status != http.StatusConflict {
					break // 409 while the first request still runs
				}
			}
			var created run.RunCreatedResponse
			if err := json.Unmarshal([]byte(body), &created); err != nil || status != http.StatusCreated {
				t.Fatalf("retry: status=%d body=%s, want the created run", status, body)
			}
			if ids := projectRunIDs(t, owner.member); len(ids) != 1 || !ids[created.RunID] {
				t.Fatalf("runs = %v, want only %s", ids, created.RunID)
			}
			waitRunTerminal(t, owner.member, projectID, created.RunID, 10*time.Second)
		})
	}
}

// TestPanickingMutationIsRecorded: a handler that panics completes its
// record with the 500 the caller got, instead of leaving a claim that a
// retry would run again.
func TestPanickingMutationIsRecorded(t *testing.T) {
	member := newTestPiper(t, Config{OutputDir: t.TempDir()})
	if err := member.CreateProject(context.Background(), "project-1"); err != nil {
		t.Fatal(err)
	}
	member.repos.PipelineTemplate = nil // the handler's first use of it panics
	send := func() int {
		req := httptest.NewRequest(http.MethodDelete, "/api/projects/project-1/pipeline-templates/any", nil)
		req.Header.Set(projectclient.IdempotencyKeyHeader, "panic-key")
		return memberRequest(t, member, security.ProjectRoleMember, req).Code
	}
	if first, retry := send(), send(); first != http.StatusInternalServerError || retry != first {
		t.Fatalf("first=%d retry=%d, want the 500 stored and replayed", first, retry)
	}
}

// TestShutdownLeavesAMutationUnrecorded: stopping the execution plane ends a
// mutation that is still running, and its claim stays incomplete: the
// failure the shutdown caused is not stored as the operation's result.
func TestShutdownLeavesAMutationUnrecorded(t *testing.T) {
	member := newTestPiper(t, Config{OutputDir: t.TempDir()})
	if err := member.CreateProject(context.Background(), "project-1"); err != nil {
		t.Fatal(err)
	}
	held := &heldMutations{MutationRepository: member.repos.ProjectMutation, claimed: make(chan context.Context, 1), release: make(chan struct{})}
	member.repos.ProjectMutation = held
	answered := make(chan int, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/api/projects/project-1/runs", strings.NewReader(recordedRunBody))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(projectclient.IdempotencyKeyHeader, "run-key")
		answered <- memberRequest(t, member, security.ProjectRoleMember, req).Code
	}()
	mutation := <-held.claimed
	member.stopCtx() // as Close does before it closes the store
	<-mutation.Done()
	close(held.release)
	if status := <-answered; status != http.StatusInternalServerError {
		t.Fatalf("status = %d, want the cancelled operation's 500", status)
	}
	var completed bool
	if err := member.repos.DB().QueryRow(`SELECT completed FROM project_mutations WHERE idempotency_key='run-key'`).Scan(&completed); err != nil || completed {
		t.Fatalf("completed = %v, %v; want an incomplete claim", completed, err)
	}
}
