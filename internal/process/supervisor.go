package process

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/loykin/provisr/core"
	"github.com/loykin/provisr/core/history"
)

// ExitHandler receives the normalized exit status ("stopped", "failed") for a
// managed process. A registered handler is invoked at most once and may run on
// provisr's event delivery goroutine, so it must be concurrency-safe.
type ExitHandler func(status string)

type exitRegistration struct {
	pid int
	fn  ExitHandler
}

// exitSink dispatches EventStop notifications to per-process onExit handlers
// and unregisters the process from the manager after exit.
type exitSink struct {
	mu        sync.Mutex
	callbacks map[string]exitRegistration
	pending   map[string][]history.Event
}

func newExitSink() *exitSink {
	return &exitSink{
		callbacks: make(map[string]exitRegistration),
		pending:   make(map[string][]history.Event),
	}
}

func (s *exitSink) register(name string, fn ExitHandler) {
	if fn == nil {
		return
	}
	s.mu.Lock()
	s.callbacks[name] = exitRegistration{fn: fn}
	delete(s.pending, name)
	s.mu.Unlock()
}

func (s *exitSink) deregister(name string) {
	s.mu.Lock()
	delete(s.callbacks, name)
	delete(s.pending, name)
	s.mu.Unlock()
}

func (s *exitSink) bindPID(name string, pid int) {
	var fn ExitHandler
	var status string

	s.mu.Lock()
	reg, ok := s.callbacks[name]
	if !ok {
		s.mu.Unlock()
		return
	}
	reg.pid = pid
	s.callbacks[name] = reg
	for _, evt := range s.pending[name] {
		if evt.Record.PID == pid {
			fn = reg.fn
			status = evt.Record.LastStatus
			delete(s.callbacks, name)
			break
		}
	}
	delete(s.pending, name)
	s.mu.Unlock()

	if fn != nil {
		fn(status)
	}
}

func (s *exitSink) Send(_ context.Context, evt history.Event) error {
	if evt.Type != history.EventStop {
		return nil
	}
	name := evt.Record.Name

	var fn ExitHandler
	s.mu.Lock()
	reg, ok := s.callbacks[name]
	if !ok {
		s.mu.Unlock()
		return nil
	}
	if reg.pid == 0 {
		s.pending[name] = append(s.pending[name], evt)
		s.mu.Unlock()
		return nil
	}
	if reg.pid == evt.Record.PID {
		fn = reg.fn
		delete(s.callbacks, name)
	}
	s.mu.Unlock()

	if fn != nil {
		fn(evt.Record.LastStatus)
	}
	return nil
}

// ProcessSupervisor tracks named processes via provisr core.Manager.
type ProcessSupervisor struct {
	manager *core.Manager
	sink    *exitSink
}

// NewProcessSupervisor creates an empty supervisor.
func NewProcessSupervisor() *ProcessSupervisor {
	mgr := core.New()
	sink := newExitSink()
	mgr.SetHistorySinks(sink)
	return &ProcessSupervisor{manager: mgr, sink: sink}
}

// Start launches a process and tracks its lifecycle under spec.Name.
// If a process with the same name is already running it is stopped first.
// When spec.LogFile is set, stdout and stderr are appended to that file.
func (s *ProcessSupervisor) Start(spec ProcessSpec, onExit ExitHandler) (pid int, endpoint string, err error) {
	args := ExpandArgs(spec.Command, spec.Env)

	if spec.LogFile != "" {
		if mkErr := os.MkdirAll(filepath.Dir(spec.LogFile), 0o755); mkErr != nil {
			return 0, "", fmt.Errorf("create log dir for %q: %w", spec.LogFile, mkErr)
		}
		// Append (>>), so that the process goes on at the new end of the file
		// when processlog has cut it.
		// Using `"$@"` with `--` correctly handles args that contain spaces or quotes.
		// exec, so the process a stop waits for is the command, not the shell.
		args = append([]string{"sh", "-c", `exec "$@" >> "$PIPER_LOG_FILE" 2>&1`, "--"}, args...)
		// Copy Env to avoid mutating the caller's map.
		newEnv := make(map[string]string, len(spec.Env)+1)
		for k, v := range spec.Env {
			newEnv[k] = v
		}
		newEnv["PIPER_LOG_FILE"] = spec.LogFile
		spec.Env = newEnv
	}

	env := make([]string, 0, len(spec.Env)+2)
	for k, v := range spec.Env {
		env = append(env, k+"="+v)
	}
	if spec.GPUs != "" {
		env = append(env,
			"CUDA_VISIBLE_DEVICES="+spec.GPUs,
			"ROCR_VISIBLE_DEVICES="+spec.GPUs,
		)
	}

	pspec := core.Spec{
		Name:    spec.Name,
		Args:    args,
		Env:     env,
		WorkDir: spec.Dir,
		PIDFile: spec.PIDFile,
	}

	// Stop any running instance before registering the callback for the new one.
	// provisr waits for actual process exit and returns an error if it
	// cannot guarantee that the old instance is gone.
	if err := s.manager.Stop(spec.Name, 5*time.Second); err != nil && !isNotFound(err) {
		return 0, "", fmt.Errorf("stop existing process %q: %w", spec.Name, err)
	}

	// Register callback for the new start after the old process has stopped.
	s.sink.register(spec.Name, onExit)

	// Register also starts the process.
	if err := s.manager.Register(pspec); err != nil {
		s.sink.deregister(spec.Name)
		return 0, "", err
	}

	st, err := s.manager.Status(spec.Name)
	if err != nil {
		s.sink.deregister(spec.Name)
		return 0, "", err
	}
	s.sink.bindPID(spec.Name, st.PID)

	endpoint = fmt.Sprintf("http://127.0.0.1:%d", spec.Port)
	return st.PID, endpoint, nil
}

// Recover reattaches to a process recorded in spec.PIDFile. Process identity,
// liveness, and PID reuse validation are owned by provisr.
func (s *ProcessSupervisor) Recover(spec ProcessSpec, onExit ExitHandler) (pid int, running bool, err error) {
	s.sink.register(spec.Name, onExit)
	if err := s.manager.Recover(core.Spec{
		Name:    spec.Name,
		PIDFile: spec.PIDFile,
	}); err != nil {
		s.sink.deregister(spec.Name)
		return 0, false, err
	}

	st, err := s.manager.Status(spec.Name)
	if err != nil {
		s.sink.deregister(spec.Name)
		return 0, false, err
	}
	if !st.Running || st.PID <= 0 {
		s.sink.deregister(spec.Name)
		return 0, false, nil
	}
	s.sink.bindPID(spec.Name, st.PID)
	return st.PID, true, nil
}

// Stop marks a tracked process as intentionally stopped and signals it.
// Stopping a non-existent process is a no-op.
func (s *ProcessSupervisor) Stop(name string) error {
	err := s.manager.Stop(name, 5*time.Second)
	if err != nil && isNotFound(err) {
		return nil
	}
	return err
}

// Running returns whether the process that has the name now still runs. It
// answers false for a later process of the same name.
func (s *ProcessSupervisor) Running(name string) func() bool {
	now, _ := s.manager.Status(name)
	return func() bool {
		st, err := s.manager.Status(name)
		return err == nil && st.Running && st.PID == now.PID
	}
}

func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "not found") || strings.Contains(msg, "not registered")
}

// Active returns the names of all currently running or starting processes.
func (s *ProcessSupervisor) Active() []string {
	statuses, err := s.manager.StatusAll("")
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(statuses))
	for _, st := range statuses {
		if st.State != "stopped" && st.State != "failed" && st.State != "" {
			names = append(names, st.Name)
		}
	}
	return names
}
