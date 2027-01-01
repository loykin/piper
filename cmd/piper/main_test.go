package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestCompletionCommandIsDisabled(t *testing.T) {
	if !rootCmd.CompletionOptions.DisableDefaultCmd {
		t.Fatal("completion command must not be exposed")
	}
}

// A command that fails says why and no more; one that was typed wrong also says
// how to use it.
func TestUsageIsForTheCommandLineOnly(t *testing.T) {
	failing := &cobra.Command{Use: "failing", RunE: func(*cobra.Command, []string) error { return errors.New("the reason") }}
	rootCmd.AddCommand(failing)
	t.Cleanup(func() {
		rootCmd.RemoveCommand(failing)
		rootCmd.SetArgs(nil)
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
	})
	for _, tc := range []struct {
		args  []string
		usage bool
	}{{[]string{"failing", "--nope"}, true}, {[]string{"failing"}, false}} {
		var out bytes.Buffer
		rootCmd.SetOut(&out)
		rootCmd.SetErr(&out)
		rootCmd.SetArgs(tc.args)
		if err := rootCmd.Execute(); err == nil {
			t.Fatalf("%v did not fail", tc.args)
		}
		if strings.Contains(out.String(), "Usage:") != tc.usage || !tc.usage && out.String() != "Error: the reason\n" {
			t.Errorf("%v printed %q", tc.args, out.String())
		}
	}
}
