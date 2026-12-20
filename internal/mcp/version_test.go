package mcp

import "testing"

func TestValidateProtocolVersionHeader(t *testing.T) {
	cases := []struct {
		name         string
		header       string
		isInitialize bool
		wantErr      bool
	}{
		{"missing on initialize is ok", "", true, false},
		{"missing on non-initialize is rejected", "", false, true},
		{"supported version", ProtocolVersion20251125, false, false},
		{"older supported version", ProtocolVersion20250618, false, false},
		{"unsupported version", "2024-01-01", false, true},
		{"initialize negotiates in its body, not the header", "2024-01-01", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateProtocolVersionHeader(tc.header, tc.isInitialize)
			if (err != nil) != tc.wantErr {
				t.Errorf("ValidateProtocolVersionHeader(%q, %v) err = %v, wantErr %v", tc.header, tc.isInitialize, err, tc.wantErr)
			}
		})
	}
}

func TestNegotiateProtocolVersion(t *testing.T) {
	for requested, want := range map[string]string{
		ProtocolVersion20251125: ProtocolVersion20251125,
		ProtocolVersion20250618: ProtocolVersion20250618,
		"1999-01-01":            ProtocolVersion20251125,
		"":                      ProtocolVersion20251125,
	} {
		if got := NegotiateProtocolVersion(requested); got != want {
			t.Errorf("NegotiateProtocolVersion(%q) = %q, want %q", requested, got, want)
		}
	}
}
