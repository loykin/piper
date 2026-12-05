package memberclient

import (
	"errors"
	"fmt"
	"testing"

	"github.com/loykin/piper/pkg/pipeline"
	"github.com/loykin/piper/pkg/statsstore"
)

func TestRPCErrorEnvelopeRestoresStableSentinel(t *testing.T) {
	original := fmt.Errorf("%w: clickhouse timed out", statsstore.ErrBackendUnavailable)
	encoded := EncodeRPCError(original)
	decoded := DecodeRPCError(encoded)
	if !errors.Is(decoded, statsstore.ErrBackendUnavailable) {
		t.Fatalf("decoded error = %v", decoded)
	}
	if decoded.Error() == statsstore.ErrBackendUnavailable.Error() {
		t.Fatalf("backend detail was lost: %v", decoded)
	}
}

// An invalid run input crosses the tunnel with its message unchanged, so the
// Home answers 400 with the Member's words.
func TestInvalidRunInputRoundTripsWithItsMessage(t *testing.T) {
	original := pipeline.InvalidRunInput(errors.New("template version v1 no longer exists"))
	decoded := DecodeRPCError(EncodeRPCError(original))
	if !errors.Is(decoded, pipeline.ErrInvalidRunInput) || decoded.Error() != "template version v1 no longer exists" {
		t.Fatalf("decoded error = %v", decoded)
	}
}

// Submit requests carry exactly one pipeline source.
func TestSubmitRequestsCarryExactlyOneSource(t *testing.T) {
	cases := []struct {
		yaml, version string
		ok            bool
	}{
		{"metadata: {}", "", true},
		{"", "v1", true},
		{"", "", false},
		{"metadata: {}", "v1", false},
	}
	for _, c := range cases {
		runErr := SubmitRunRequest{YAML: c.yaml, TemplateVersionID: c.version}.Validate()
		sweepErr := SubmitSweepRequest{YAML: c.yaml, TemplateVersionID: c.version}.Validate()
		for name, err := range map[string]error{"run": runErr, "sweep": sweepErr} {
			if c.ok && err != nil {
				t.Errorf("%s yaml=%q version=%q: unexpected %v", name, c.yaml, c.version, err)
			}
			if !c.ok && !errors.Is(err, pipeline.ErrInvalidRunInput) {
				t.Errorf("%s yaml=%q version=%q: err = %v, want pipeline.ErrInvalidRunInput", name, c.yaml, c.version, err)
			}
		}
	}
}
