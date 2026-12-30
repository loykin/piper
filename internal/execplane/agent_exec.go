package execplane

// This file wires agent exec interception into any binary that imports
// "github.com/loykin/piper". The baremetal driver calls os.Executable()
// to find the current binary, then runs it with "agent exec --task-file=..."
// as a subprocess. Without this init(), binaries that embed piper as a
// library would re-enter main() instead of executing the step.
//
// The init() below intercepts "agent exec" args early and exits after
// the step completes, so main() never runs in subprocess mode.

import (
	"context"
	"flag"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	pdriver "github.com/loykin/piper/internal/pipeline/pipelinedriver"
	agentpkg "github.com/loykin/piper/internal/pipeline/worker/agent"
	"github.com/loykin/piper/internal/workloadlog"
)

func init() {
	if len(os.Args) < 3 || os.Args[1] != "agent" || os.Args[2] != "exec" {
		return
	}
	os.Exit(runEmbeddedAgentExec())
}

func runEmbeddedAgentExec() int {
	fs := flag.NewFlagSet("agent exec", flag.ContinueOnError)
	taskFile := fs.String("task-file", "", "")
	outputDir := fs.String("output-dir", "", "")
	inputDir := fs.String("input-dir", "", "")
	preparedRoot := fs.String("prepared-root", "", "")
	resultFile := fs.String("result-file", "", "")

	args := os.Args[3:] // strip "agent exec"
	if err := fs.Parse(args); err != nil {
		slog.Error("agent exec: parse flags", "err", err)
		return 1
	}

	if len(fs.Args()) != 0 {
		slog.Error("agent exec: unexpected positional arguments", "args", fs.Args())
		return 1
	}

	// A stop signals the whole process group, the step's command included, and
	// kills the group when this process has not ended in time. So the agent
	// ends only after its command: received and dropped, not ignored, because
	// the command would inherit that.
	stops := make(chan os.Signal, 1)
	signal.Notify(stops, os.Interrupt, syscall.SIGTERM)
	if os.Getpid() == 1 {
		// In a container a stop signals only this process. Passed on, the
		// command can end, and its log is stored within the grace period.
		go func() {
			for s := range stops {
				signalOthers(s)
			}
		}()
	}

	task, err := agentpkg.DecodeTaskFile(*taskFile)
	if err != nil {
		slog.Error("agent exec: decode task", "err", err)
		return 1
	}

	stepLog, err := agentpkg.OpenStepLog(*outputDir, task)
	if err != nil {
		slog.Error("agent exec: open step log", "err", err)
		return 1
	}
	// The agent's own messages (slog's default handler) belong to the step's
	// log too.
	log.SetOutput(stepLog.Writer(workloadlog.StreamStderr))

	r, err := agentpkg.New(agentpkg.Config{
		Log:          stepLog,
		Access:       task.Access,
		OutputDir:    *outputDir,
		InputDir:     *inputDir,
		PreparedRoot: *preparedRoot,
		GitUser:      pdriver.EnvValue(task.Env, "PIPER_GIT_USER"),
		GitToken:     pdriver.EnvValue(task.Env, "PIPER_GIT_TOKEN"),
	})
	if err != nil {
		slog.Error("agent exec: init runner", "err", err)
		return 1
	}

	result := r.Run(context.Background(), task)
	if err := agentpkg.DeliverResult(result, *resultFile); err != nil {
		slog.Error("agent exec: deliver result", "err", err)
		return 1
	}
	return 0
}
