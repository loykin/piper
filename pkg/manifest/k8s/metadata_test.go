package k8s

import (
	"strings"
	"testing"
)

func TestRuntimeSelectorUsesSameEncodingAsLabels(t *testing.T) {
	runtimeID := " Runtime/One. "
	labels := map[string]string{LabelRuntimeID: LabelValue(runtimeID)}
	want := ManagedSelector() + "," + LabelRuntimeID + "=" + labels[LabelRuntimeID]
	if got := RuntimeSelector(runtimeID); got != want {
		t.Fatalf("RuntimeSelector() = %q, want %q", got, want)
	}
}

func TestLabelValueProducesValidBoundaries(t *testing.T) {
	got := LabelValue("..worker/id.." + "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789")
	if len(got) > 63 {
		t.Fatalf("label value length = %d", len(got))
	}
	if got == "" || got[0] == '-' || got[0] == '_' || got[0] == '.' {
		t.Fatalf("invalid label start: %q", got)
	}
	last := got[len(got)-1]
	if last == '-' || last == '_' || last == '.' {
		t.Fatalf("invalid label end: %q", got)
	}
}

func TestSafeNameMax(t *testing.T) {
	if got := SafeNameMax("Short_Name", 52); got != "short-name" {
		t.Fatalf("short name = %q, want unchanged SafeName result", got)
	}
	long := strings.Repeat("a", 80)
	got := SafeNameMax(long, 52)
	if len(got) > 52 {
		t.Fatalf("len = %d, want <= 52", len(got))
	}
	if other := SafeNameMax(long+"b", 52); other == got {
		t.Fatalf("names differing past the cut collided: %q", got)
	}
}

func TestSafeNameKeepsShortNamesAndSeparatesLongOnes(t *testing.T) {
	if got := SafeName("Project_1--My.Service"); got != "project-1--my-service" {
		t.Fatalf("short name = %q, want plain sanitized name", got)
	}
	exact := strings.Repeat("a", 63)
	if got := SafeName(exact); got != exact {
		t.Fatalf("63-char name changed: %q", got)
	}
	shared := strings.Repeat("x", 63)
	a, b := SafeName(shared+"-model-a"), SafeName(shared+"-model-b")
	if len(a) > 63 || len(b) > 63 {
		t.Fatalf("names exceed 63 chars: %d, %d", len(a), len(b))
	}
	if a == b {
		t.Fatalf("two long names sharing a 63-char prefix collided: %q", a)
	}
	if a != SafeName(shared+"-model-a") {
		t.Fatal("SafeName is not stable for the same input")
	}
}
