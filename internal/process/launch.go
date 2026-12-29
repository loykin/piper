package process

import (
	"fmt"
	"strings"
)

// LaunchArgs returns what follows `sh -c` to run the lines of setup and the prepare
// commands, in order and until one fails, and then to become command. The commands are
// the script's parameters and are never parsed as shell: Kubernetes puts a credential
// into $(NAME) after Piper has written the script.
func LaunchArgs(setup []string, prepare [][]string, command []string) []string {
	var script strings.Builder
	script.WriteString("set -e\n")
	for _, line := range setup {
		script.WriteString(line + "\n")
	}
	var params []string
	add := func(words []string) {
		for _, word := range words {
			params = append(params, word)
			fmt.Fprintf(&script, ` "${%d}"`, len(params))
		}
		script.WriteString("\n")
	}
	for _, words := range prepare {
		add(words)
	}
	script.WriteString("exec")
	add(command)
	return append([]string{script.String(), "sh"}, params...)
}
