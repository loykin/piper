package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/logsink"
)

func TestLogFileMasksEnvValuesAndKeepsEveryLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "step.log")
	l, err := OpenLogFile(path, []string{"TOKEN=dummy-qa-value-42"})
	if err != nil {
		t.Fatal(err)
	}
	out := l.Writer(logsink.StreamStdout)
	_, _ = out.Write([]byte("value is dummy-qa-value-42 here\n\n  no newline"))
	out.Close()
	_, _ = l.Writer(logsink.StreamStderr).Write([]byte("failed\n"))

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, raw := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		line := ParseLogLine(raw)
		if line.Ts.IsZero() {
			t.Fatalf("no time in %q", raw)
		}
		got = append(got, line.Stream+"|"+line.Text)
	}
	want := "stdout|value is [REDACTED] here,stdout|,stdout|  no newline,stderr|failed"
	if strings.Join(got, ",") != want {
		t.Fatalf("lines = %q, want %q", got, want)
	}
}
