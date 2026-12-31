// Package retention runs the jobs that delete old data and keeps what each did
// last. A job knows its data and how long it is kept; this package knows
// neither a table nor a folder.
package retention

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Result counts what a job deleted, by kind.
type Result map[string]int64

// Job deletes what is due at now. It may delete something and fail as well.
type Job interface {
	Name() string
	Run(ctx context.Context, now time.Time) (Result, error)
}

// Pass is one job's last run.
type Pass struct {
	Job     string
	At      time.Time
	Took    time.Duration
	Deleted Result
	Err     error
}

type purge struct {
	name  string
	ttl   time.Duration
	purge func(ctx context.Context, cutoff time.Time) (int64, error)
}

// Purge is a job that deletes the records older than ttl; 0 keeps them forever.
func Purge(name string, ttl time.Duration, before func(ctx context.Context, cutoff time.Time) (int64, error)) Job {
	return purge{name: name, ttl: ttl, purge: before}
}

func (p purge) Name() string { return p.name }

func (p purge) Run(ctx context.Context, now time.Time) (Result, error) {
	if p.ttl <= 0 {
		return nil, nil
	}
	n, err := p.purge(ctx, now.Add(-p.ttl))
	return Result{p.name: n}, err
}

// Runner runs its jobs one after another, in their order.
type Runner struct {
	jobs []Job

	mu   sync.Mutex
	last []Pass
}

func NewRunner(jobs ...Job) *Runner { return &Runner{jobs: jobs} }

// Run lets every job delete what is due. A job that fails is logged and does
// not stop the next.
func (r *Runner) Run(ctx context.Context) {
	passes := make([]Pass, 0, len(r.jobs))
	for _, job := range r.jobs {
		start := time.Now().UTC()
		deleted, err := job.Run(ctx, start)
		passes = append(passes, Pass{Job: job.Name(), At: start, Took: time.Since(start), Deleted: deleted, Err: err})
		if err != nil {
			slog.Warn("retention failed", "job", job.Name(), "err", err)
		}
		for kind, n := range deleted {
			if n > 0 {
				slog.Info("retention deleted", "job", job.Name(), "kind", kind, "count", n)
			}
		}
	}
	r.mu.Lock()
	r.last = passes
	r.mu.Unlock()
}

// Last is what each job did in the last pass; empty before the first ended.
func (r *Runner) Last() []Pass {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Pass(nil), r.last...)
}
