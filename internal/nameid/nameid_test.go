package nameid

import (
	"regexp"
	"strings"
	"testing"
)

func TestOfAndName(t *testing.T) {
	long := strings.Repeat("a", 99)
	for name, want := range map[string]string{
		"iris":             "iris",
		"House Price / v2": "house-price-v2",
		"../..":            "unnamed",
		"예측 모델":            "예측-모델",
		"run:step":         "run-step",
		"x-20260101":       "x-20260101",
		long:               long,
	} {
		for _, part := range []string{"", "-0", "-v3", "-20260101-000000"} {
			id := Of(name, New()+part)
			if !strings.HasPrefix(id, want+"-") || !strings.HasSuffix(id, part) || Name(id) != want {
				t.Errorf("Of(%q) = %q with name %q, want %q", name, id, Name(id), want)
			}
		}
	}
	if got := Name("run-1"); got != "run-1" {
		t.Errorf("Name of another id = %q", got)
	}
}

func TestNew(t *testing.T) {
	a, b := New(), New()
	if a == b || !regexp.MustCompile(`^\d{8}-\d{6}-[0-9a-f]{8}$`).MatchString(a) {
		t.Fatalf("New() = %q, %q", a, b)
	}
}
