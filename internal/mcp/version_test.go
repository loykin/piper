package mcp

import "testing"

func TestNegotiateProtocolVersion(t *testing.T) {
	for requested, want := range map[string]string{
		ProtocolVersion20251125: ProtocolVersion20251125,
		ProtocolVersion20250618: ProtocolVersion20250618,
		"1999-01-01":            ProtocolVersion20251125,
	} {
		if got := NegotiateProtocolVersion(requested); got != want {
			t.Errorf("NegotiateProtocolVersion(%q) = %q, want %q", requested, got, want)
		}
	}
}
