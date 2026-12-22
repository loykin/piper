// Package mcp implements the transport- and protocol-level pieces of the
// Model Context Protocol (MCP) Streamable HTTP transport that
// docs/design/jupyter-mcp-execution.md §8 specifies: JSON-RPC 2.0 message framing,
// MCP-Protocol-Version negotiation, Origin/Host allowlisting (DNS-rebinding
// defense), and transport session bookkeeping (design doc §8.1: "domain execution
// state is never stored in MCP session memory" — this package only ever tracks
// which identity/project/client a session ID belongs to, never any Piper
// domain object).
//
// This package deliberately knows nothing about Piper's domain model
// (notebooks, executions, ...) so a later MCP surface for a different
// domain can reuse it — see design doc §4.1's package-boundary rule, the
// same "protocol package must not import the domain package" discipline
// internal/notebook/execution.Service already follows for Gin.
package mcp

import "encoding/json"

// JSONRPCVersion is the only JSON-RPC version MCP uses.
const JSONRPCVersion = "2.0"

// Standard JSON-RPC 2.0 error codes (https://www.jsonrpc.org/specification#error_object).
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
)

// RequestID is a JSON-RPC id: string, number, or (for a notification) absent.
// json.RawMessage round-trips whichever form the client sent without Piper
// needing to normalize it.
type RequestID = json.RawMessage

// Request is one JSON-RPC 2.0 request or notification. A notification is a
// Request with a nil/empty ID — RawID reports which.
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      RequestID       `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// IsNotification reports whether r carries no id, per JSON-RPC 2.0 §4.1 —
// the server MUST NOT reply to a notification.
func (r Request) IsNotification() bool {
	return len(r.ID) == 0 || string(r.ID) == "null"
}

// Response is one JSON-RPC 2.0 response — exactly one of Result/Error is set.
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      RequestID       `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *ErrorObject    `json:"error,omitempty"`
}

// ErrorObject is a JSON-RPC 2.0 error.
type ErrorObject struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func newErrorResponse(id RequestID, code int, message string) *Response {
	return &Response{JSONRPC: JSONRPCVersion, ID: id, Error: &ErrorObject{Code: code, Message: message}}
}

func newResultResponse(id RequestID, result any) *Response {
	raw, err := json.Marshal(result)
	if err != nil {
		return newErrorResponse(id, CodeInternalError, "failed to encode result")
	}
	return &Response{JSONRPC: JSONRPCVersion, ID: id, Result: raw}
}

// ParseMessage decodes raw into one JSON-RPC request or notification. On
// failure it returns the error response to send instead: Parse error for
// invalid JSON, Invalid Request for JSON that is not one request object. An
// array is the latter: neither protocol version Piper supports has JSON-RPC
// batches (removed from MCP in 2025-06-18).
func ParseMessage(raw []byte) (Request, *Response) {
	if !json.Valid(raw) {
		return Request{}, newErrorResponse(nil, CodeParseError, "invalid JSON")
	}
	var req Request
	if err := json.Unmarshal(raw, &req); err != nil || req.Method == "" {
		return Request{}, newErrorResponse(nil, CodeInvalidRequest, "the body must be a single JSON-RPC request object")
	}
	return req, nil
}
