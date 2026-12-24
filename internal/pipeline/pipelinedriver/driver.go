package pipelinedriver

import (
	"context"
	"strings"
	"time"

	"github.com/loykin/piper/internal/logsink"
	"github.com/loykin/piper/internal/proto"
)

// Handle identifies a running runtime resource (subprocess, container, or K8s Job).
type Handle struct {
	RuntimeKey string // sanitized unique key: runtimeID-runID-stepName-aAttempt
	ProjectID  string
	TaskID     string
	RunID      string
	StepName   string
	Attempt    int
	// Deadline is when the runtime stops the step (proto.Task.Deadline). Nil
	// means no limit, also for a step Recover finds already ended: its own
	// result counts. K8s leaves it nil and enforces the limit itself.
	Deadline *time.Time
	// ResultPath is the HOST-side path to the AgentResult JSON.
	// Empty for K8s (result is in the pod termination log, read via K8s API)
	// and Docker (result is copied out of the exited container).
	ResultPath string
	// TaskPath is the HOST-side path to the task JSON file, when a driver
	// stages one for piper agent exec. It may contain resolved secrets.
	TaskPath string
	// LogPath is the HOST-side file the agent writes the step's output to
	// (agent.LogFile). The runtime follows it and removes it with its read
	// offset once the step is over. Empty when the driver streams the
	// container's output to ExecSpec.LogSink instead.
	LogPath string
}

// Exit is the terminal state returned by Wait.
// Exactly one of Result or InfraFailure is set, unless the driver read the
// result file and returned it directly in Result.
type Exit struct {
	// Result is set when the driver could parse the AgentResult itself
	// (K8s reads the termination log via K8s API; Docker copies the result
	// file out of the container).
	// When set it is authoritative; ResultPath is ignored.
	Result *proto.TaskResult

	// ResultPath is the HOST-side path to the AgentResult JSON file written
	// by piper agent exec. The caller reads this file to get the result.
	// Empty when Result is already set or when InfraFailure occurred.
	ResultPath string

	// InfraFailure is set when the runtime infrastructure failed (OOM, SIGKILL
	// without writing a result file, K8s Job disappeared, etc.).
	// Nil means the result file or Result field is authoritative.
	InfraFailure error
}

// ExecSpec is the ENVIRONMENT-AGNOSTIC description of what to execute.
// Each Driver translates this into its own runtime primitives internally.
// The Worker never needs to know about container paths, binary injection, or
// mount configuration — all of that lives inside the Driver.
type ExecSpec struct {
	RuntimeKey string

	// Image is the resolved container image. Empty for baremetal (no container).
	// Must be pre-resolved by the worker before calling Driver.Start(); drivers
	// must not re-derive this from the task payload.
	Image string

	// Namespace is the resolved K8s namespace. Empty for baremetal and docker
	// (ignored by those drivers). Pre-resolved and validated by the K8s worker.
	Namespace string

	// InputDir and OutputDir are the agent's input staging and output
	// roots, in the execution environment's own filesystem: the host's
	// OutputDir/work for baremetal, container paths for docker and k8s
	// (outputs stay inside the container and reach the host only through
	// the artifact store). Planned by internal/access, passed to
	// piper agent exec as --input-dir/--output-dir. The store URL and token
	// are not here: they travel only in the task file (task.Access).
	InputDir  string
	OutputDir string

	// LogSink receives the output of drivers that stream it (docker, k8s). A
	// driver that returns a Handle.LogPath does not use it.
	LogSink logsink.LogSink
}

// Driver manages the lifecycle of execution environments for pipeline steps.
// Implementations are responsible for:
//   - Translating ExecSpec into runtime-specific configuration (paths, mounts, args)
//   - Calling BuildAgentExec internally with the correct environment-side paths
//   - Returning the result through Exit: a HOST-side ResultPath, or a parsed
//     Result when the result never lands on the host
//
// Implementations must be safe for concurrent use.
type Driver interface {
	// Start launches a new execution unit (subprocess / container / K8s Job)
	// for the given task and returns a Handle for tracking.
	Start(ctx context.Context, task *proto.Task, spec ExecSpec) (Handle, error)

	// Wait blocks until the execution unit reaches a terminal state or ctx
	// is cancelled. The returned Exit contains either a parsed Result or a
	// host-side ResultPath that the caller should read.
	Wait(ctx context.Context, handle Handle) (Exit, error)

	// Stop signals the execution unit to stop and waits up to grace for a
	// clean exit before force-killing.
	Stop(ctx context.Context, handle Handle, grace time.Duration) error

	// Recover re-attaches to the execution unit an earlier process started for
	// this attempt under runtimeKey (Start's ExecSpec.RuntimeKey). Wait on the
	// returned Handle gives the result of a unit that ended meanwhile, and an
	// InfraFailure for one that is gone. An error only means that the driver
	// could not look; the caller asks again.
	Recover(ctx context.Context, task *proto.Task, runtimeKey string) (Handle, error)
}

// TaskHandle is the Handle of task's current attempt, without what only the
// driver knows (its paths, and whether a recovered unit still has a deadline).
func TaskHandle(task *proto.Task, runtimeKey string) Handle {
	return Handle{
		RuntimeKey: runtimeKey,
		ProjectID:  task.ProjectID,
		TaskID:     task.ID,
		RunID:      task.RunID,
		StepName:   task.StepName,
		Attempt:    max(task.Attempt, 1),
	}
}

// EnvValue returns the value for key from KEY=value env entries.
func EnvValue(env []string, key string) string {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return strings.TrimPrefix(kv, prefix)
		}
	}
	return ""
}

// Observable is an optional interface implemented by drivers that require a
// background reconcile loop (e.g. K8s, which polls the K8s API for Job status).
// The Worker calls Observe(ctx) in a background goroutine when present.
type Observable interface {
	Observe(ctx context.Context)
}

// RunStopper is implemented by runtimes that can atomically stop all execution
// units for a run, including units the runtime does not track.
type RunStopper interface {
	StopRun(ctx context.Context, runID, namespace string) error
}
