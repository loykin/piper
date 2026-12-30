// Package process is the hostserver.Engine that runs servers as processes of this
// host. provisr, behind process.ProcessSupervisor, starts, stops and finds them.
package process

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/loykin/piper/internal/hostserver"
	processinfra "github.com/loykin/piper/internal/process"
	"github.com/loykin/piper/internal/processlog"
	"github.com/loykin/piper/internal/workloadlog"
)

// Engine runs the servers of one directory.
type Engine struct {
	supervisor *processinfra.ProcessSupervisor
	dir        string
}

var _ hostserver.Engine = (*Engine)(nil)

// New returns the engine that keeps the PID, meta and log files of its servers, and
// the work directory of one that has none, in dir. It belongs to one installation and
// one kind of server, so that nobody adopts another's.
func New(dir string) *Engine {
	return &Engine{supervisor: processinfra.NewProcessSupervisor(), dir: dir}
}

const metaExt = ".meta.json" // a hostserver.Server

func (e *Engine) file(id, ext string) string { return filepath.Join(e.dir, id+ext) }

// workDir is where a server runs whose spec names no directory: like the filesystem of
// a container it is new at each start and gone after the end. No name has a dot, so it
// is none of the engine's files.
func (e *Engine) workDir(id string) string { return e.file(id, "") }

// Run starts the process spec describes, with an empty log. The engine sets its
// name, port and files, and its directory if it has none.
func (e *Engine) Run(_ context.Context, s hostserver.Server, spec processinfra.ProcessSpec, onExit func(hostserver.Exit)) error {
	spec.Name, spec.Port = s.ID(), s.Port
	spec.PIDFile, spec.LogFile = e.file(s.ID(), ".pid"), e.file(s.ID(), ".log")
	if err := processlog.Reset(spec.LogFile); err != nil {
		return fmt.Errorf("empty the log: %w", err)
	}
	workDir := e.workDir(s.ID())
	if spec.Dir == "" {
		if err := os.RemoveAll(workDir); err != nil {
			return fmt.Errorf("empty the work directory: %w", err)
		}
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			return err
		}
		spec.Dir = workDir
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	meta := e.file(s.ID(), metaExt)
	if err := os.WriteFile(meta, data, 0o644); err != nil {
		return err
	}
	over := track(meta, workDir, spec.LogFile)
	if _, _, err := e.supervisor.Start(spec, func(status string) { onExit(over(status)) }); err != nil {
		over("")
		return err
	}
	return nil
}

// track keeps the log of a server under its limit until the returned function, which
// takes the status the supervisor gives an exit, ends what is kept of the server.
func track(meta, workDir, log string) (over func(status string) hostserver.Exit) {
	stopLimit := processlog.KeepUnderLimit(log)
	return func(status string) hostserver.Exit {
		_ = os.Remove(meta)
		if err := os.RemoveAll(workDir); err != nil {
			slog.Warn("host server: cannot delete a work directory", "dir", workDir, "err", err)
		}
		stopLimit()
		exit := hostserver.Exit{Failed: status == "failed"}
		if exit.Failed {
			exit.LastLine = workloadlog.Last(func(emit func(workloadlog.Line) error) error {
				return processlog.Read(context.Background(), log, "", nil, emit)
			})
		}
		return exit
	}
}

// Stop implements hostserver.Engine.
func (e *Engine) Stop(_ context.Context, projectID, name string) error {
	return e.supervisor.Stop(hostserver.ID(projectID, name))
}

// Logs implements hostserver.Engine.
func (e *Engine) Logs(ctx context.Context, projectID, name, cursor string, follow bool, emit func(workloadlog.Line) error) error {
	id := hostserver.ID(projectID, name)
	var running func() bool
	if follow {
		running = e.supervisor.Running(id)
	}
	return processlog.Read(ctx, e.file(id, ".log"), cursor, running, emit)
}

// RemoveLog implements hostserver.Engine.
func (e *Engine) RemoveLog(projectID, name string) error {
	return processlog.Remove(e.file(hostserver.ID(projectID, name), ".log"))
}

// Recover implements hostserver.Engine. How a process ended that nobody watched is
// not known; it is lost.
func (e *Engine) Recover(_ context.Context, found func(hostserver.Server) func(hostserver.Exit), ended func(hostserver.Server, hostserver.Exit)) error {
	entries, err := os.ReadDir(e.dir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), metaExt) {
			continue
		}
		meta := filepath.Join(e.dir, entry.Name())
		var s hostserver.Server
		data, err := os.ReadFile(meta)
		if err == nil {
			err = json.Unmarshal(data, &s)
		}
		if err != nil {
			slog.Warn("host server: cannot read what is kept of a process", "file", meta, "err", err)
			_ = os.Remove(meta)
			continue
		}
		over := track(meta, e.workDir(s.ID()), e.file(s.ID(), ".log"))
		exits := make(chan hostserver.Exit, 1) // it can exit before found has returned
		_, running, err := e.supervisor.Recover(processinfra.ProcessSpec{Name: s.ID(), PIDFile: e.file(s.ID(), ".pid")}, func(status string) {
			exits <- over(status)
		})
		if err != nil || !running {
			over("")
			ended(s, hostserver.Exit{Lost: true})
			continue
		}
		onExit := found(s)
		go func() { onExit(<-exits) }()
	}
	return nil
}
