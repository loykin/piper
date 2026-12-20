package mcp

import "fmt"

// The MCP protocol versions Piper implements. The tools and resources Piper
// serves have the same shape in both (docs/design/mcp-access-tokens.md).
const (
	ProtocolVersion20251125 = "2025-11-25"
	ProtocolVersion20250618 = "2025-06-18"
)

// ProtocolVersionHeader is the Streamable HTTP header that names the
// negotiated version on every request after initialize.
const ProtocolVersionHeader = "MCP-Protocol-Version"

// SupportedProtocolVersions is the version-negotiation set, newest first. It
// is checked against the "MCP-Protocol-Version" HTTP header (design doc
// §8.1); NegotiateProtocolVersion answers an "initialize" request from it.
var SupportedProtocolVersions = []string{ProtocolVersion20251125, ProtocolVersion20250618}

// NegotiateProtocolVersion is the version an "initialize" answer carries,
// following the MCP lifecycle: the requested version when Piper supports
// it, otherwise the newest one Piper supports, and the client decides
// whether to continue.
func NegotiateProtocolVersion(requested string) string {
	if IsSupportedProtocolVersion(requested) {
		return requested
	}
	return SupportedProtocolVersions[0]
}

// IsSupportedProtocolVersion reports whether v is one Piper accepts.
func IsSupportedProtocolVersion(v string) bool {
	for _, sv := range SupportedProtocolVersions {
		if sv == v {
			return true
		}
	}
	return false
}

// ErrUnsupportedProtocolVersion is returned by ValidateProtocolVersionHeader
// when the header is present but not in SupportedProtocolVersions.
type ErrUnsupportedProtocolVersion struct{ Got string }

func (e *ErrUnsupportedProtocolVersion) Error() string {
	return fmt.Sprintf("mcp: unsupported MCP-Protocol-Version %q (supported: %v)", e.Got, SupportedProtocolVersions)
}

// ValidateProtocolVersionHeader validates the "MCP-Protocol-Version" HTTP
// header per design doc §8.1's negotiation requirement.
//
// Per the MCP Streamable HTTP transport spec, the version of an
// "initialize" request is negotiated through its body
// (NegotiateProtocolVersion), so the header is not checked there; every
// request after that MUST carry a supported version.
func ValidateProtocolVersionHeader(header string, isInitialize bool) error {
	if isInitialize {
		return nil
	}
	if header == "" {
		return fmt.Errorf("mcp: missing required MCP-Protocol-Version header")
	}
	if !IsSupportedProtocolVersion(header) {
		return &ErrUnsupportedProtocolVersion{Got: header}
	}
	return nil
}
