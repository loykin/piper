package agent

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/loykin/piper/internal/logsink"
	"github.com/loykin/piper/internal/redact"
)

// LogFile is the file a baremetal step's output goes to (--log-file). The
// server follows it, so the step does not depend on the server being up.
// Each line is "<RFC3339Nano time> <stream> <text>" (ParseLogLine).
type LogFile struct {
	mu      sync.Mutex
	file    *os.File
	secrets []string
}

// OpenLogFile appends to the file the driver created. Values of env are
// credentials the step gets: they are masked before a line reaches the disk.
func OpenLogFile(path string, env []string) (*LogFile, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &LogFile{file: f, secrets: logsink.ValuesFromEnv(env)}, nil
}

func (l *LogFile) writeLine(stream, line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = fmt.Fprintf(l.file, "%s %s %s\n", time.Now().UTC().Format(time.RFC3339Nano), stream, redact.Values(line, l.secrets))
}

// Writer writes what it is given as lines of stream.
func (l *LogFile) Writer(stream string) *lineWriter {
	return &lineWriter{writeLine: func(line string) { l.writeLine(stream, line) }}
}

// ParseLogLine is the inverse of LogFile's line format.
func ParseLogLine(line string) logsink.LogLine {
	ts, rest, _ := strings.Cut(line, " ")
	stream, text, _ := strings.Cut(rest, " ")
	at, _ := time.Parse(time.RFC3339Nano, ts)
	return logsink.LogLine{Ts: at, Stream: stream, Text: text}
}
