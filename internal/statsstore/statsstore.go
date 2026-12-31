// Package statsstore defines Piper's backend-neutral contracts for run
// metrics. A Member owns the metrics of its runs; Home routes queries to that
// Member and does not replicate the underlying data.
package statsstore

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

var ErrBackendUnavailable = errors.New("statistics backend unavailable")

const (
	DefaultPageLimit = 1000
	MaxPageLimit     = 5000
)

func NormalizeLimit(limit int) int {
	if limit <= 0 {
		return DefaultPageLimit
	}
	if limit > MaxPageLimit {
		return MaxPageLimit
	}
	return limit
}

type MetricPoint struct {
	ID        int64     `json:"id"`
	EventID   string    `json:"event_id,omitempty"`
	ProjectID string    `json:"project_id"`
	RunID     string    `json:"run_id"`
	StepName  string    `json:"step_name"`
	Key       string    `json:"key"`
	Value     float64   `json:"value"`
	Ts        time.Time `json:"ts"`
}

type MetricQuery struct {
	ProjectID string
	RunID     string
	StepName  string
	Keys      []string
	Cursor    string
	Since     time.Time
	Until     time.Time
	Limit     int
}

type MetricPage struct {
	Points     []MetricPoint `json:"points"`
	NextCursor string        `json:"next_cursor,omitempty"`
	// Pending observations remain readable during an outage. Only a complete
	// history can be used to compare runs.
	partialErr error
}

type MetricBackend interface {
	AppendMetrics(ctx context.Context, points []MetricPoint) error
	// QueryMetrics returns ascending record IDs. Empty StepName includes all steps.
	QueryMetrics(ctx context.Context, query MetricQuery) (MetricPage, error)
	PurgeProjectMetrics(ctx context.Context, projectID string) error
	// PurgeRunMetrics removes the metrics of these runs of the project.
	PurgeRunMetrics(ctx context.Context, projectID string, runIDs []string) error
}

// Capabilities is what the configured metric backend supports.
type Capabilities struct {
	TimeRange       bool
	MetricKeyFilter bool
	// MetricsBackend names the backend that serves metrics: "sqlite" or
	// "postgres" for the built-in database, or the external backend's scheme
	// ("elasticsearch", "clickhouse", "influxdb") when stats.metrics.url is
	// set.
	MetricsBackend string
}

// Health is the current state of the store's spool and backends.
type Health struct {
	Healthy      bool
	Degraded     bool
	PendingBytes int64
	LastError    string
}

// Store owns the lifecycle of the metric backend. closeFn is invoked at most
// once.
type Store struct {
	Metrics      MetricBackend
	Capabilities Capabilities

	closeOnce sync.Once
	closeFn   func() error
	closeErr  error
	healthFn  func() Health
}

func NewStore(metrics MetricBackend, capabilities Capabilities, closeFn func() error) *Store {
	return &Store{Metrics: metrics, Capabilities: capabilities, closeFn: closeFn}
}

// PurgeProject removes the project's metrics.
func (s *Store) PurgeProject(ctx context.Context, projectID string) error {
	if err := s.Metrics.PurgeProjectMetrics(ctx, projectID); err != nil {
		return fmt.Errorf("%w: purge project metrics: %w", ErrBackendUnavailable, err)
	}
	return nil
}

// PurgeRuns removes the metrics of runs of the project.
func (s *Store) PurgeRuns(ctx context.Context, projectID string, runIDs []string) error {
	if len(runIDs) == 0 {
		return nil
	}
	if err := s.Metrics.PurgeRunMetrics(ctx, projectID, runIDs); err != nil {
		return fmt.Errorf("%w: purge metrics of runs: %w", ErrBackendUnavailable, err)
	}
	return nil
}

func (s *Store) Health() Health {
	if s == nil || s.healthFn == nil {
		return Health{Healthy: true}
	}
	return s.healthFn()
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.closeOnce.Do(func() {
		if s.closeFn != nil {
			s.closeErr = s.closeFn()
		}
	})
	return s.closeErr
}
