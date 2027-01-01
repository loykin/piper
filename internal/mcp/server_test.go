package mcp

import (
	"context"
	"encoding/json"
	"testing"
)

func testServer() *Server {
	return &Server{
		Info: ServerInfo{Name: "piper-test", Version: "0.0.0"},
		Tools: map[string]Tool{
			"echo": {
				Definition: ToolDefinition{
					Name:        "echo",
					InputSchema: json.RawMessage(`{"type":"object"}`),
					Annotations: ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: false},
				},
				Handler: func(_ context.Context, args json.RawMessage) (*ToolCallResult, error) {
					return TextResult("ok", map[string]string{"echo": string(args)})
				},
			},
			"boom": {
				Definition: ToolDefinition{Name: "boom", InputSchema: json.RawMessage(`{"type":"object"}`)},
				Handler: func(_ context.Context, _ json.RawMessage) (*ToolCallResult, error) {
					return nil, errBoom
				},
			},
		},
		ResourceTemplates: []ResourceTemplate{
			{URITemplate: "piper://projects/{project_id}/widgets/{id}", Name: "widget"},
		},
		ReadResource: func(_ context.Context, uri string) (*ReadResourceResult, error) {
			if uri == "piper://projects/p1/widgets/missing" {
				return nil, &ProtocolError{Code: CodeInvalidParams, Message: "not found"}
			}
			return &ReadResourceResult{Contents: []ResourceContents{{URI: uri, Text: "hello"}}}, nil
		},
	}
}

var errBoom = errTest("boom")

type errTest string

func (e errTest) Error() string { return string(e) }

func mustHandle(t *testing.T, s *Server, raw string) *Response {
	t.Helper()
	req, invalid := ParseMessage([]byte(raw))
	if invalid != nil {
		return invalid
	}
	resp := s.Handle(context.Background(), req)
	if resp == nil {
		t.Fatalf("expected a response for: %s", raw)
	}
	return resp
}

func TestInitialize(t *testing.T) {
	s := testServer()
	resp := mustHandle(t, s, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","clientInfo":{"name":"tester"}}}`)
	if resp.Error != nil {
		t.Fatalf("unexpected error: %+v", resp.Error)
	}
	var result InitializeResult
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		t.Fatal(err)
	}
	if result.ProtocolVersion != ProtocolVersion20251125 {
		t.Errorf("protocolVersion = %q", result.ProtocolVersion)
	}
	if result.Capabilities.Tools == nil || result.Capabilities.Resources == nil {
		t.Errorf("expected tools+resources capabilities, got %+v", result.Capabilities)
	}
}

// initialize negotiates: a supported version is answered as requested, an
// unsupported one with the newest version Piper supports.
func TestInitializeNegotiatesVersion(t *testing.T) {
	s := testServer()
	for requested, want := range map[string]string{
		ProtocolVersion20250618: ProtocolVersion20250618,
		ProtocolVersion20251125: ProtocolVersion20251125,
		"1999-01-01":            ProtocolVersion20251125,
	} {
		resp := mustHandle(t, s, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"`+requested+`","clientInfo":{"name":"tester"}}}`)
		if resp.Error != nil {
			t.Fatalf("initialize %s: unexpected error %+v", requested, resp.Error)
		}
		var result InitializeResult
		if err := json.Unmarshal(resp.Result, &result); err != nil {
			t.Fatal(err)
		}
		if result.ProtocolVersion != want {
			t.Errorf("initialize %s: protocolVersion = %q, want %q", requested, result.ProtocolVersion, want)
		}
	}
}

// protocolVersion is a required initialize parameter: without it there is
// no version to negotiate.
func TestInitializeRequiresProtocolVersion(t *testing.T) {
	s := testServer()
	for _, params := range []string{
		`{"clientInfo":{"name":"tester"}}`,
		`{"protocolVersion":null,"clientInfo":{"name":"tester"}}`,
		`{"protocolVersion":"","clientInfo":{"name":"tester"}}`,
		`null`,
	} {
		resp := mustHandle(t, s, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":`+params+`}`)
		if resp.Error == nil || resp.Error.Code != CodeInvalidParams {
			t.Errorf("initialize with params %s = %+v, want error %d", params, resp, CodeInvalidParams)
		}
	}
}

func TestNotificationsInitializedNoResponse(t *testing.T) {
	s := testServer()
	resp := s.Handle(context.Background(), Request{JSONRPC: JSONRPCVersion, Method: "notifications/initialized"})
	if resp != nil {
		t.Fatal("expected no response for a notification")
	}
}

func TestPing(t *testing.T) {
	s := testServer()
	resp := mustHandle(t, s, `{"jsonrpc":"2.0","id":"p1","method":"ping"}`)
	if resp.Error != nil {
		t.Fatalf("unexpected error: %+v", resp.Error)
	}
}

func TestToolsList(t *testing.T) {
	s := testServer()
	resp := mustHandle(t, s, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if resp.Error != nil {
		t.Fatalf("unexpected error: %+v", resp.Error)
	}
	var out struct {
		Tools []ToolDefinition `json:"tools"`
	}
	if err := json.Unmarshal(resp.Result, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Tools) != 2 {
		t.Fatalf("expected 2 tools, got %d", len(out.Tools))
	}
}

func TestToolsCallSuccess(t *testing.T) {
	s := testServer()
	resp := mustHandle(t, s, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo","arguments":{"x":1}}}`)
	if resp.Error != nil {
		t.Fatalf("unexpected error: %+v", resp.Error)
	}
	var result ToolCallResult
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Errorf("expected success, got isError result")
	}
	if len(result.StructuredContent) == 0 {
		t.Error("expected structuredContent to be populated")
	}
	if len(result.Content) != 2 || result.Content[0].Text != "ok" || result.Content[1].Text != string(result.StructuredContent) {
		t.Errorf("content = %+v, want the summary and the structured content as text", result.Content)
	}
}

func TestToolsCallUnknownTool(t *testing.T) {
	s := testServer()
	resp := mustHandle(t, s, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"nope","arguments":{}}}`)
	if resp.Error == nil {
		t.Fatal("expected a JSON-RPC error for an unknown tool")
	}
	if resp.Error.Code != CodeInvalidParams {
		t.Errorf("code = %d, want %d", resp.Error.Code, CodeInvalidParams)
	}
}

func TestToolsCallHandlerErrorBecomesIsError(t *testing.T) {
	s := testServer()
	resp := mustHandle(t, s, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"boom","arguments":{}}}`)
	if resp.Error != nil {
		t.Fatalf("handler errors should not become JSON-RPC errors, got %+v", resp.Error)
	}
	var result ToolCallResult
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		t.Fatal(err)
	}
	if !result.IsError {
		t.Error("expected isError:true")
	}
}

func TestResourceTemplatesList(t *testing.T) {
	s := testServer()
	resp := mustHandle(t, s, `{"jsonrpc":"2.0","id":6,"method":"resources/templates/list"}`)
	if resp.Error != nil {
		t.Fatalf("unexpected error: %+v", resp.Error)
	}
	var out struct {
		ResourceTemplates []ResourceTemplate `json:"resourceTemplates"`
	}
	if err := json.Unmarshal(resp.Result, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.ResourceTemplates) != 1 {
		t.Fatalf("expected 1 template, got %d", len(out.ResourceTemplates))
	}
}

func TestResourcesReadSuccess(t *testing.T) {
	s := testServer()
	resp := mustHandle(t, s, `{"jsonrpc":"2.0","id":7,"method":"resources/read","params":{"uri":"piper://projects/p1/widgets/w1"}}`)
	if resp.Error != nil {
		t.Fatalf("unexpected error: %+v", resp.Error)
	}
}

func TestResourcesReadProtocolError(t *testing.T) {
	s := testServer()
	resp := mustHandle(t, s, `{"jsonrpc":"2.0","id":8,"method":"resources/read","params":{"uri":"piper://projects/p1/widgets/missing"}}`)
	if resp.Error == nil {
		t.Fatal("expected a JSON-RPC error")
	}
	if resp.Error.Code != CodeInvalidParams {
		t.Errorf("code = %d, want %d", resp.Error.Code, CodeInvalidParams)
	}
}

func TestUnknownMethod(t *testing.T) {
	s := testServer()
	resp := mustHandle(t, s, `{"jsonrpc":"2.0","id":9,"method":"nope/nope"}`)
	if resp.Error == nil || resp.Error.Code != CodeMethodNotFound {
		t.Fatalf("expected method-not-found, got %+v", resp.Error)
	}
}

// A body is one request object. A batch array is not one (MCP removed
// JSON-RPC batching in 2025-06-18), whatever it holds.
func TestParseMessageErrors(t *testing.T) {
	for raw, want := range map[string]int{
		`not json`: CodeParseError,
		``:         CodeParseError,
		`[{"jsonrpc":"2.0","id":1,"method":"ping"`:                                                  CodeParseError,
		`[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","id":2,"method":"tools/list"}]`: CodeInvalidRequest,
		`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`:                                                CodeInvalidRequest,
		`[{"jsonrpc":"2.0","method":"notifications/initialized"}]`:                                  CodeInvalidRequest,
		`[]`:   CodeInvalidRequest,
		`null`: CodeInvalidRequest,
		`{}`:   CodeInvalidRequest,
	} {
		_, resp := ParseMessage([]byte(raw))
		if resp == nil || resp.Error == nil || resp.Error.Code != want || len(resp.ID) != 0 {
			t.Errorf("ParseMessage(%s) = %+v, want error %d with no id", raw, resp, want)
		}
	}
}
