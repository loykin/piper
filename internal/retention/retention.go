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
// before deletes some of them and is called until it finds none.
func Purge(name string, ttl time.Duration, before func(ctx context.Context, cutoff time.Time) (int64, error)) Job {
	return purge{name: name, ttl: ttl, purge: before}
}

type step struct {
	name string
	run  func(ctx context.Context) (int64, error)
}

// Step is a job of one function, whose count is of the kind name.
func Step(name string, run func(ctx context.Context) (int64, error)) Job { return step{name, run} }

func (s step) Name() string { return s.name }

func (s step) Run(ctx context.Context, _ time.Time) (Result, error) {
	n, err := s.run(ctx)
	return Result{s.name: n}, err
}

func (p purge) Name() string { return p.name }

func (p purge) Run(ctx context.Context, now time.Time) (Result, error) {
	if p.ttl <= 0 {
		return nil, nil
	}
	var all int64
	for {
		n, err := p.purge(ctx, now.Add(-p.ttl))
		all += n
		if err != nil || n == 0 {
			return Result{p.name: all}, err
		}
	}
}

// Runner runs its jobs one after another, in their order.
type Runner struct {
	jobs []Job

	mu   sync.Mutex
	last []Pass
}

func NewRunner(jobs ...Job) *Runner { return &Runner{jobs: jobs} }

// A pass costs little when nothing is due; what is late by an hour does no harm.
const (
	firstPass = time.Minute
	everyPass = time.Hour
)

// Loop runs a pass soon after the start and then every hour, until ctx ends.
func (r *Runner) Loop(ctx context.Context) {
	timer := time.NewTimer(firstPass)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			r.Run(ctx)
			timer.Reset(everyPass)
		}
	}
}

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
