package process

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func launch(t *testing.T, setup []string, prepare [][]string, command []string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "sh", append([]string{"-c"}, LaunchArgs(setup, prepare, command)...)...)
	cmd.Dir = t.TempDir()
	out, err := cmd.Output()
	return string(out), err
}

func TestLaunchArgsRunsInOrder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "work dir")
	got, err := launch(t, []string{"mkdir '" + dir + "'", "cd '" + dir + "'"}, [][]string{
		{"sh", "-c", "echo one > file"},
		{"sh", "-c", "echo two >> file"},
	}, []string{"cat", "file"})
	if err != nil || got != "one\ntwo\n" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestLaunchArgsStopsAtAFailure(t *testing.T) {
	got, err := launch(t, nil, [][]string{{"echo", "first"}, {"false"}, {"echo", "second"}}, []string{"echo", "command"})
	if err == nil || got != "first\n" {
		t.Fatalf("got %q, %v", got, err)
	}
}

// Whatever a word holds, it arrives as it is, also past the ninth.
func TestLaunchArgsDoesNotParseWords(t *testing.T) {
	words := []string{"", "a b", "it's", `"`, "$HOME", "$(echo no)", "`echo no`", "two\nlines", "; exit 3", "ten", "-e", "ä"}
	format := []string{"printf", "[%s]"}
	want := ""
	for _, w := range words {
		want += "[" + w + "]"
	}
	command := append(format, words...)
	got, err := launch(t, nil, [][]string{command}, command)
	if err != nil || got != want+want {
		t.Fatalf("got %q, %v; want it twice: %q", got, err, want)
	}
}
