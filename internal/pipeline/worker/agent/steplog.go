package agent

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/redact"
	"github.com/loykin/piper/internal/storage"
	"github.com/loykin/piper/internal/workloadlog"
)

// StepLog takes all output of one attempt. It masks each line and writes it to
// the agent's own stdout or stderr, where docker and k8s keep it, and to a file
// (workloadlog.Format), which is the live log on baremetal and is stored when
// the attempt is over.
type StepLog struct {
	key, path string
	secrets   []string

	mu   sync.Mutex
	file *os.File
}

// OpenStepLog starts the log of task's attempt under outputDir. The values
// of task.Env come from credentials: they are masked.
func OpenStepLog(outputDir string, task *proto.Task) (*StepLog, error) {
	if err := checkTaskNames(task, task.StepName); err != nil {
		return nil, err
	}
	key := objectkey.StepLog(task.ProjectID, task.RunID, task.StepName, max(task.Attempt, 1))
	path := objectkey.LocalPath(outputDir, key)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &StepLog{key: key, path: path, secrets: redact.ValuesFromEnv(task.Env), file: f}, nil
}

func (l *StepLog) writeLine(stream, text string) {
	text = redact.Values(text, l.secrets)
	own := os.Stdout
	if stream == workloadlog.StreamStderr {
		own = os.Stderr
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = fmt.Fprintln(own, text)
	_, _ = fmt.Fprintln(l.file, workloadlog.Format(workloadlog.Line{Ts: time.Now(), Stream: stream, Text: text}))
}

// Writer writes what it is given as lines of stream.
func (l *StepLog) Writer(stream string) *lineWriter {
	return &lineWriter{writeLine: func(line string) { l.writeLine(stream, line) }}
}

// store puts the file into the step's artifact store and removes it. After an
// error it stays, and takes further lines.
func (l *StepLog) store(ctx context.Context, st storage.Store) error {
	f, err := os.Open(l.path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := st.Put(ctx, l.key, f, size); err != nil {
		return err
	}
	_ = l.file.Close()
	return os.Remove(l.path)
}
