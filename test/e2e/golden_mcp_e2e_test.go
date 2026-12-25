//go:build golden_e2e

// The AI-agent step of the golden path (docs/design/mcp-access-tokens.md):
// a project member creates an agent token over REST and gives it to a real
// MCP client (the official Go SDK, streamable HTTP, the token as a bearer
// header). The client initializes at 2025-06-18, lists the tools, reads the
// notebook server the golden path launched and asks to run three cells in a
// row. Under the default execution policy (approval_required) each waits for
// an admin, who approves it over REST; the client then reads the cell's output
// from the execution's result document.
// Revoking the token makes the client's next call fail with 401.
package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// goldenAgentNotebook is the notebook the agent writes its cell into, apart
// from the template's train_iris.ipynb, which later runs read unchanged.
const goldenAgentNotebook = "agent.ipynb"

// goldenAgentOverMCP runs the agent step against the golden project's
// running notebook server. c is the golden admin's session.
func goldenAgentOverMCP(t *testing.T, base string, c *goldenClient) {
	t.Helper()
	api := "/api/projects/" + goldenProject

	// A token needs a membership; the golden admin is a system admin who
	// created the project, which does not make them a member.
	c.expect(t, http.MethodPost, api+"/members", map[string]string{"username": "golden", "role": "admin"}, http.StatusCreated, nil)
	var created struct {
		AgentToken struct {
			ID string `json:"id"`
		} `json:"agent_token"`
		Secret string `json:"secret"`
	}
	c.expect(t, http.MethodPost, api+"/agent-tokens",
		map[string]any{"name": "golden-agent", "role": "member", "expires_in_days": 1}, http.StatusCreated, &created)
	if !strings.HasPrefix(created.Secret, "piper_agent_") {
		t.Fatalf("agent token secret %q lacks the piper_agent_ prefix", created.Secret)
	}

	// The client holds only the token: no cookie jar, so nothing but the
	// bearer header authenticates it.
	transport := &goldenBearer{token: created.Secret, next: http.DefaultTransport}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "piper-golden-e2e", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   base + api + "/mcp",
		HTTPClient: &http.Client{Transport: transport, Timeout: time.Minute},
		// Piper serves POST only; the standalone GET stream is optional.
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-06-18"})
	if err != nil {
		t.Fatalf("MCP initialize: %v", err)
	}
	defer func() { _ = session.Close() }()
	if got := session.InitializeResult().ProtocolVersion; got != "2025-06-18" {
		t.Fatalf("negotiated protocol version = %q, want 2025-06-18", got)
	}

	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = true
	}
	for _, want := range []string{"piper_list_notebook_servers", "piper_read_notebook", "piper_execute_cell", "piper_get_execution", "piper_cancel_execution"} {
		if !names[want] {
			t.Fatalf("tools/list lacks %s: %v", want, names)
		}
	}

	// Read the state the golden path created.
	var servers struct {
		Servers []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"servers"`
	}
	goldenCallTool(ctx, t, session, "piper_list_notebook_servers", map[string]any{}, &servers)
	if len(servers.Servers) != 1 || servers.Servers[0].Name != goldenNotebook || servers.Servers[0].Status != "running" {
		t.Fatalf("piper_list_notebook_servers = %+v, want %s running", servers.Servers, goldenNotebook)
	}

	// Ask to run a cell: the default policy holds it for an admin.
	type executionResult struct {
		Execution struct {
			ID           string `json:"id"`
			Status       string `json:"status"`
			ClientID     string `json:"client_id"`
			ErrorMessage string `json:"error_message"`
		} `json:"execution"`
		ResultURI string `json:"result_uri"`
	}
	runCell := func(code, want string) {
		t.Helper()
		var requested executionResult
		goldenCallTool(ctx, t, session, "piper_execute_cell", map[string]any{
			"name": goldenNotebook, "path": goldenAgentNotebook, "code": code, "create_if_missing": true,
		}, &requested)
		exec := requested.Execution
		if exec.Status != "awaiting_approval" || exec.ClientID != "piper-golden-e2e" {
			t.Fatalf("piper_execute_cell = %+v, want awaiting_approval for client piper-golden-e2e", exec)
		}
		c.expect(t, http.MethodPost, api+"/notebook-executions/"+exec.ID+"/approve", nil, http.StatusNoContent, nil)

		var done executionResult
		goldenWait(t, 3*time.Minute, "agent cell executed", func() (bool, string) {
			goldenCallTool(ctx, t, session, "piper_get_execution", map[string]any{"execution_id": exec.ID}, &done)
			switch done.Execution.Status {
			case "succeeded":
				return true, ""
			case "failed", "timed_out", "conflicted", "cancelled":
				t.Fatalf("agent cell execution %s: %s", done.Execution.Status, done.Execution.ErrorMessage)
			}
			return false, done.Execution.Status
		})
		// The cell's output is in the result document the execution produced.
		result, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: done.ResultURI})
		if err != nil {
			t.Fatalf("resources/read %s: %v", done.ResultURI, err)
		}
		if len(result.Contents) != 1 || !strings.Contains(result.Contents[0].Text, want) {
			t.Fatalf("result document of %s lacks the cell output %q: %+v", exec.ID, want, result.Contents)
		}
	}
	// Executions of one notebook run on its one kernel: x survives.
	runCell(`x = 40; print("golden agent", x + 1)`, "golden agent 41")
	runCell(`x += 1; print("golden agent", x + 1)`, "golden agent 42")
	runCell(`x += 1; print("golden agent", x + 1)`, "golden agent 43")

	// Revoke: the same client's next call is refused at the Home.
	c.expect(t, http.MethodDelete, api+"/agent-tokens/"+created.AgentToken.ID, nil, http.StatusNoContent, nil)
	if _, err := session.ListTools(ctx, nil); err == nil {
		t.Fatal("tools/list after revoke succeeded")
	}
	if got := transport.lastStatus(); got != http.StatusUnauthorized {
		t.Fatalf("tools/list after revoke answered %d, want 401", got)
	}
}

// goldenCallTool calls an MCP tool and decodes its structured content into
// out; a tool error fails the test.
func goldenCallTool(ctx context.Context, t *testing.T, session *mcp.ClientSession, name string, args map[string]any, out any) {
	t.Helper()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("tools/call %s: %v", name, err)
	}
	if res.IsError {
		text := ""
		for _, content := range res.Content {
			if tc, ok := content.(*mcp.TextContent); ok {
				text += tc.Text
			}
		}
		t.Fatalf("tools/call %s: tool error: %s", name, text)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatalf("tools/call %s: decode %s: %v", name, raw, err)
	}
}

// goldenBearer sends the agent token as the bearer credential, as the
// client configurations the Agent Access page offers do, and records the
// status of the last response.
type goldenBearer struct {
	token string
	next  http.RoundTripper

	mu     sync.Mutex
	status int
}

func (b *goldenBearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", fmt.Sprintf("Bearer %s", b.token))
	resp, err := b.next.RoundTrip(r)
	if err == nil {
		b.mu.Lock()
		b.status = resp.StatusCode
		b.mu.Unlock()
	}
	return resp, err
}

func (b *goldenBearer) lastStatus() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.status
}
