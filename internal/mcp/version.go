package mcp

import "slices"

// The MCP protocol versions Piper implements. The tools and resources Piper
// serves have the same shape in both (docs/design/mcp-access-tokens.md).
const (
	ProtocolVersion20251125 = "2025-11-25"
	ProtocolVersion20250618 = "2025-06-18"
)

// ProtocolVersionHeader is the Streamable HTTP header that names the
// session's negotiated version on every request after initialize.
const ProtocolVersionHeader = "MCP-Protocol-Version"

// SupportedProtocolVersions is the version-negotiation set, newest first.
var SupportedProtocolVersions = []string{ProtocolVersion20251125, ProtocolVersion20250618}

// NegotiateProtocolVersion is the version an "initialize" answer carries,
// following the MCP lifecycle: the requested version when Piper supports
// it, otherwise the newest one Piper supports, and the client decides
// whether to continue. It is decided once: the session keeps it
// (Session.ProtocolVersion).
func NegotiateProtocolVersion(requested string) string {
	if slices.Contains(SupportedProtocolVersions, requested) {
		return requested
	}
	return SupportedProtocolVersions[0]
}
