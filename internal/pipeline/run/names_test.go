package run

import (
	"errors"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/pipeline"
)

func TestCheckNames(t *testing.T) {
	for _, tc := range []struct {
		check func(string) error
		name  string
		ok    bool
	}{
		{CheckName, "", true},
		{CheckName, strings.Repeat("가", MaxNameLength), true},
		{CheckName, strings.Repeat("a", MaxNameLength+1), false},
		{CheckName, "a\x00b", false},
		{CheckName, "..", true},
		{CheckExperiment, "", true},
		{CheckExperiment, "a/../b", true},
		{CheckExperiment, "...", true},
		{CheckExperiment, ".", false},
		{CheckExperiment, "..", false},
		{CheckExperiment, "a\x00b", false},
	} {
		if err := tc.check(tc.name); (err == nil) != tc.ok || (err != nil && !errors.Is(err, pipeline.ErrInvalidRunInput)) {
			t.Errorf("check(%.20q) = %v, want ok = %v", tc.name, err, tc.ok)
		}
	}
}
