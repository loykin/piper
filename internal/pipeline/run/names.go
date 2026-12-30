package run

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/loykin/piper/internal/pipeline"
)

// MaxNameLength is how many characters the name of a run may have.
const MaxNameLength = 200

// CheckName says why a run cannot have this name.
func CheckName(name string) error {
	if utf8.RuneCountInString(name) > MaxNameLength {
		return pipeline.InvalidRunInput(fmt.Errorf("a run name has at most %d characters", MaxNameLength))
	}
	if strings.ContainsRune(name, 0) { // PostgreSQL cannot store it
		return pipeline.InvalidRunInput(errors.New("a run name cannot contain a NUL character"))
	}
	return nil
}

// CheckExperiment says why an experiment cannot have this name. Its page has
// the name in its path, where a browser resolves dots.
func CheckExperiment(name string) error {
	if name == "." || name == ".." {
		return pipeline.InvalidRunInput(fmt.Errorf("an experiment cannot be named %q", name))
	}
	if strings.ContainsRune(name, 0) {
		return pipeline.InvalidRunInput(errors.New("an experiment name cannot contain a NUL character"))
	}
	return nil
}
