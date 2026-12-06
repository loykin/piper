package memberclient

import (
	"errors"
	"fmt"
	"testing"
)

func TestRPCErrorEnvelopeRestoresMemberUnavailable(t *testing.T) {
	original := fmt.Errorf("%w: member-1 disconnected", ErrMemberUnavailable)
	decoded := DecodeRPCError(EncodeRPCError(original))
	if !errors.Is(decoded, ErrMemberUnavailable) {
		t.Fatalf("decoded error = %v", decoded)
	}
	if decoded.Error() == ErrMemberUnavailable.Error() {
		t.Fatalf("detail was lost: %v", decoded)
	}
}

func TestRPCErrorEnvelopeKeepsOtherMessages(t *testing.T) {
	decoded := DecodeRPCError(EncodeRPCError(errors.New("delete project: disk full")))
	if errors.Is(decoded, ErrMemberUnavailable) || decoded.Error() != "delete project: disk full" {
		t.Fatalf("decoded error = %v", decoded)
	}
}
