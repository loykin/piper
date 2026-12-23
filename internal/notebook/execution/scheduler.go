package execution

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Default concurrency/timeout/size limits — the exact values from design
// doc §11.1's YAML block, expressed as Go constants per the task's decision
// to keep this a plain overridable-defaults struct rather than build full
// YAML config wiring in this phase (documented in cmd/piper/config's
// NotebookExecutionConfig).
const (
	DefaultMaxRunningPerNotebook = 1
	DefaultMaxQueuedPerProject   = 20
	DefaultCellTimeout           = 5 * time.Minute
	DefaultExecutionTimeout      = time.Hour
	DefaultInlineOutputBytes     = 65536
	DefaultFileReadBytes         = 1048576
)

// Limits holds the concurrency and size limits from design doc §11.1.
type Limits struct {
	MaxRunningPerNotebook int
	MaxQueuedPerProject   int
	CellTimeout           time.Duration
	ExecutionTimeout      time.Duration
	InlineOutputBytes     int
	FileReadBytes         int
}

// DefaultLimits returns the design doc's default values.
func DefaultLimits() Limits {
	return Limits{
		MaxRunningPerNotebook: DefaultMaxRunningPerNotebook,
		MaxQueuedPerProject:   DefaultMaxQueuedPerProject,
		CellTimeout:           DefaultCellTimeout,
		ExecutionTimeout:      DefaultExecutionTimeout,
		InlineOutputBytes:     DefaultInlineOutputBytes,
		FileReadBytes:         DefaultFileReadBytes,
	}
}

// ValidateConfig validates the notebook_execution.* fields both config
// layers (cmd/piper/config's CLI/viper config and piper.Config's runtime
// config) accept — a config field mistake must be rejected identically
// however the server is started, whether piper.New(cfg) is called directly
// or through the piper CLI's loader/validator.
func ValidateConfig(mcpPolicy string, maxRunningPerNotebook, maxQueuedPerProject int, cellTimeout, executionTimeout time.Duration, inlineOutputBytes, fileReadBytes int) error {
	switch mcpPolicy {
	case "", PolicyDisabled, PolicyApprovalRequired, PolicyAllowed:
	default:
		return fmt.Errorf("notebook_execution.mcp_policy must be disabled, approval_required, or allowed")
	}
	if maxRunningPerNotebook < 0 || maxQueuedPerProject < 0 {
		return fmt.Errorf("notebook_execution concurrency limits must not be negative")
	}
	if cellTimeout < 0 || executionTimeout < 0 {
		return fmt.Errorf("notebook_execution durations must not be negative")
	}
	if inlineOutputBytes < 0 || fileReadBytes < 0 {
		return fmt.Errorf("notebook_execution byte limits must not be negative")
	}
	return nil
}

// normalize replaces any zero/negative field with the design-doc default,
// so a caller supplying a partially-populated Limits (e.g. from config
// defaults merged with a zero-value struct) doesn't accidentally get
// unlimited concurrency or a zero timeout.
func (l Limits) normalize() Limits {
	d := DefaultLimits()
	if l.MaxRunningPerNotebook <= 0 {
		l.MaxRunningPerNotebook = d.MaxRunningPerNotebook
	}
	if l.MaxQueuedPerProject <= 0 {
		l.MaxQueuedPerProject = d.MaxQueuedPerProject
	}
	if l.CellTimeout <= 0 {
		l.CellTimeout = d.CellTimeout
	}
	if l.ExecutionTimeout <= 0 {
		l.ExecutionTimeout = d.ExecutionTimeout
	}
	if l.InlineOutputBytes <= 0 {
		l.InlineOutputBytes = d.InlineOutputBytes
	}
	if l.FileReadBytes <= 0 {
		l.FileReadBytes = d.FileReadBytes
	}
	return l
}

// ErrLimitExceeded is returned by the Scheduler admission checks when a
// configured concurrency limit is already at capacity. The service maps
// this to HTTP 429 (design doc §11.1: "over-limit requests get 429 Too
// Many Requests or a bounded queue instead of waiting forever" — Piper takes the 429 branch:
// CreateExecution either admits into the queued backlog immediately or
// rejects, rather than blocking the request).
var ErrLimitExceeded = newErr(ErrCodeRuntimeUnavailable, true, "concurrency limit exceeded")

// Scheduler enforces design doc §11.1's concurrency rules:
//
//   - at most max_running_per_notebook executions run per notebook server;
//   - executions of the same notebook path share its kernel, so they run one
//     after the other whatever that limit is: their cells would otherwise
//     interleave, and an interrupt or a failing cell would hit both.
//
// Admission for max_queued_per_project is backed by a repository count (the
// durable source of truth, correct across a Piper restart); run slots and
// kernel locks are in-memory semaphores scoped to this process, which is
// sufficient because only one Piper process ever owns a given runtime.type
// installation (AGENTS.md: "there is no worker process and no worker tunnel").
type Scheduler struct {
	limits Limits

	mu            sync.Mutex
	notebookSlots map[string]chan struct{} // key: projectID+"/"+notebookName
	kernelLocks   map[string]chan struct{} // key: Jupyter kernel id
}

// NewScheduler constructs a Scheduler with limits normalized against the
// design-doc defaults.
func NewScheduler(limits Limits) *Scheduler {
	return &Scheduler{
		limits:        limits.normalize(),
		notebookSlots: make(map[string]chan struct{}),
		kernelLocks:   make(map[string]chan struct{}),
	}
}

// Limits returns the scheduler's effective (normalized) limits.
func (s *Scheduler) Limits() Limits { return s.limits }

// AcquireNotebookSlot blocks until a run slot for (projectID, notebookName)
// is available or ctx is done, enforcing max_running_per_notebook. The
// returned release func MUST be called exactly once to free the slot.
func (s *Scheduler) AcquireNotebookSlot(ctx context.Context, projectID, notebookName string) (func(), error) {
	return s.acquire(ctx, s.notebookSlots, projectID+"/"+notebookName, s.limits.MaxRunningPerNotebook)
}

// AcquireKernelLock blocks until no other execution uses kernelID or ctx is
// done. The returned release func MUST be called exactly once.
func (s *Scheduler) AcquireKernelLock(ctx context.Context, kernelID string) (func(), error) {
	return s.acquire(ctx, s.kernelLocks, kernelID, 1)
}

func (s *Scheduler) acquire(ctx context.Context, slots map[string]chan struct{}, key string, capacity int) (func(), error) {
	s.mu.Lock()
	slot, ok := slots[key]
	if !ok {
		slot = make(chan struct{}, capacity)
		slots[key] = slot
	}
	s.mu.Unlock()
	select {
	case slot <- struct{}{}:
		return func() { <-slot }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// checkQueueAdmission enforces max_queued_per_project using the repository
// count (so it stays correct across a Piper restart, unlike an in-memory
// counter). Called by Service.CreateExecution before persisting a new
// queued/awaiting_approval row.
func (s *Scheduler) checkQueueAdmission(ctx context.Context, repo Repository, projectID string) error {
	n, err := repo.CountQueuedExecutions(ctx, projectID)
	if err != nil {
		return fmt.Errorf("execution: check queue admission: %w", err)
	}
	if n >= s.limits.MaxQueuedPerProject {
		return ErrLimitExceeded
	}
	return nil
}
