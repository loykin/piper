package notebook

import (
	"fmt"
	"strings"
)

const PrepareStepCommand = "command"

// Validate checks the syntactic structure of the preparation spec.
func (s *NotebookPrepareSpec) Validate() error {
	if s == nil {
		return nil
	}
	for i, step := range s.Steps {
		if step.Type == "" {
			return fmt.Errorf("prepare.steps[%d].type is required", i)
		}
		switch step.Type {
		case PrepareStepCommand:
			if len(step.Command) == 0 {
				return fmt.Errorf("prepare.steps[%d].command is required for type %q", i, step.Type)
			}
		default:
			return fmt.Errorf("prepare.steps[%d].type %q is not supported", i, step.Type)
		}
	}
	return nil
}

// RunSteps returns the preparation steps a driver runs before the notebook
// server, in order. Validate has checked them.
func (s *NotebookPrepareSpec) RunSteps() []NotebookPrepareStep {
	if s == nil {
		return nil
	}
	return s.Steps
}

// BuildLaunchScript converts the selected preparation steps into a shell script
// that runs before the final notebook command.
func BuildLaunchScript(prefixLines []string, steps []NotebookPrepareStep, baseCommand []string, workDir string) (string, error) {
	if len(baseCommand) == 0 {
		return "", fmt.Errorf("base command must not be empty")
	}
	var b strings.Builder
	b.WriteString("set -e\n")
	for _, line := range prefixLines {
		if line == "" {
			continue
		}
		b.WriteString(line)
		if !strings.HasSuffix(line, "\n") {
			b.WriteByte('\n')
		}
	}
	if workDir != "" {
		b.WriteString("cd ")
		b.WriteString(ShellQuote(workDir))
		b.WriteByte('\n')
	}
	for _, step := range steps {
		b.WriteString(shellJoin(step.Command))
		b.WriteByte('\n')
	}
	b.WriteString("exec ")
	b.WriteString(shellJoin(baseCommand))
	b.WriteByte('\n')
	return b.String(), nil
}

func shellJoin(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = ShellQuote(arg)
	}
	return strings.Join(quoted, " ")
}

// ShellQuote quotes s as one word of a launch script.
func ShellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if isShellSafeWord(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func isShellSafeWord(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case 'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j', 'k', 'l', 'm', 'n', 'o', 'p', 'q', 'r', 's', 't', 'u', 'v', 'w', 'x', 'y', 'z',
			'A', 'B', 'C', 'D', 'E', 'F', 'G', 'H', 'I', 'J', 'K', 'L', 'M', 'N', 'O', 'P', 'Q', 'R', 'S', 'T', 'U', 'V', 'W', 'X', 'Y', 'Z',
			'0', '1', '2', '3', '4', '5', '6', '7', '8', '9', '_', '-', '.', '/', ':', ',', '=', '+', '@', '%':
		default:
			return false
		}
	}
	return true
}
