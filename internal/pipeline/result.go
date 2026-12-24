package pipeline

import (
	"fmt"
	"time"
)

type StepStatus string

const (
	StatusPending StepStatus = "pending"
	StatusRunning StepStatus = "running"
	StatusDone    StepStatus = "done"
	StatusFailed  StepStatus = "failed"
	StatusSkipped StepStatus = "skipped"
)

type StepResult struct {
	StepName  string     `json:"step_name"`
	Status    StepStatus `json:"status"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   time.Time  `json:"ended_at"`
	Err       error      `json:"-"`
	ErrMsg    string     `json:"error,omitempty"`
	Attempts  int        `json:"attempts"`
}

type RunResult struct {
	PipelineName string
	StartedAt    time.Time
	EndedAt      time.Time
	Steps        map[string]*StepResult
}

func (r *RunResult) Failed() bool {
	for _, s := range r.Steps {
		if s.Status == StatusFailed {
			return true
		}
	}
	return false
}

func PrintRunResult(res *RunResult) {
	elapsed := res.EndedAt.Sub(res.StartedAt).Round(time.Millisecond)
	fmt.Printf("\n=== pipeline %q — %s (%s) ===\n", res.PipelineName, statusLabel(res), elapsed)
	for _, step := range res.Steps {
		dur := step.EndedAt.Sub(step.StartedAt).Round(time.Millisecond)
		if step.Err != nil {
			fmt.Printf("  %-20s %s (%s, %d attempts) — %v\n", step.StepName, step.Status, dur, step.Attempts, step.Err)
		} else {
			fmt.Printf("  %-20s %s (%s)\n", step.StepName, step.Status, dur)
		}
	}
}

func statusLabel(res *RunResult) string {
	if res.Failed() {
		return "FAILED"
	}
	return "SUCCESS"
}
