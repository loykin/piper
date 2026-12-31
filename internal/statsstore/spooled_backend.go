package statsstore

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"
)

type spooledBackend struct {
	metrics MetricBackend
	spool   *diskSpool

	ctx        context.Context
	cancel     context.CancelFunc
	wake       chan struct{}
	wg         sync.WaitGroup
	deliveryMu sync.Mutex

	mu      sync.RWMutex
	lastErr error
	errGen  uint64
}

func newSpooledBackend(metrics MetricBackend, spool *diskSpool) *spooledBackend {
	ctx, cancel := context.WithCancel(context.Background())
	b := &spooledBackend{metrics: metrics, spool: spool, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1)}
	b.wg.Add(1)
	go b.loop()
	b.signal()
	return b
}

func (b *spooledBackend) AppendMetrics(ctx context.Context, points []MetricPoint) error {
	if len(points) == 0 {
		return nil
	}
	if err := b.spool.assign(points); err != nil {
		return err
	}
	values := append([]MetricPoint(nil), points...)
	if _, err := b.spool.put(spoolRecord{Metrics: values}); err != nil {
		b.setError(err)
		return err
	}
	b.signal()
	return nil
}

func (b *spooledBackend) QueryMetrics(ctx context.Context, query MetricQuery) (MetricPage, error) {
	// Keep the backend read and spool snapshot in the same delivery epoch. Without
	// this lock, flush can insert a record into the backend and acknowledge its
	// spool file between the two reads, making the record temporarily invisible.
	b.deliveryMu.Lock()
	defer b.deliveryMu.Unlock()
	page, backendErr := b.metrics.QueryMetrics(ctx, query)
	if errors.Is(backendErr, ErrInvalidCursor) {
		return MetricPage{}, backendErr
	}
	if backendErr != nil {
		if !errors.Is(backendErr, ErrBackendUnavailable) {
			backendErr = errors.Join(ErrBackendUnavailable, backendErr)
		}
		b.setError(backendErr)
		page = MetricPage{}
	}
	records, spoolErr := b.spool.records()
	if spoolErr != nil {
		return MetricPage{}, spoolErr
	}
	byEvent := make(map[string]MetricPoint, len(page.Points))
	for _, point := range page.Points {
		byEvent[metricDedupKey(point)] = point
	}
	for _, record := range records {
		for _, point := range record.record.Metrics {
			if matchMetric(point, query) {
				byEvent[metricDedupKey(point)] = point
			}
		}
	}
	points := make([]MetricPoint, 0, len(byEvent))
	for _, point := range byEvent {
		points = append(points, point)
	}
	if backendErr != nil && len(points) == 0 {
		return MetricPage{}, backendErr
	}
	sort.Slice(points, func(i, j int) bool { return points[i].ID < points[j].ID })
	merged := metricPageFrom(points, query)
	// If the spool shifted the boundary, continue from the merged page's
	// last record. Otherwise the backend may still have more records.
	if merged.NextCursor == "" {
		merged.NextCursor = page.NextCursor
	}
	merged.partialErr = backendErr
	return merged, nil
}

func (b *spooledBackend) loop() {
	defer b.wg.Done()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-b.ctx.Done():
			return
		case <-b.wake:
		case <-ticker.C:
		}
		errGen := b.errorGeneration()
		if err := b.flush(); err != nil {
			b.setError(err)
		} else {
			b.clearErrorIfGeneration(errGen)
		}
	}
}

func (b *spooledBackend) flush() error {
	b.deliveryMu.Lock()
	defer b.deliveryMu.Unlock()
	records, err := b.spool.records()
	if err != nil {
		return err
	}
	for _, record := range records {
		ctx, cancel := context.WithTimeout(b.ctx, 10*time.Second)
		err = b.metrics.AppendMetrics(ctx, record.record.Metrics)
		cancel()
		if err != nil {
			return errors.Join(ErrBackendUnavailable, err)
		}
		if err = b.spool.ack(record); err != nil {
			return err
		}
	}
	return nil
}

func (b *spooledBackend) signal() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

func (b *spooledBackend) close() { b.cancel(); b.wg.Wait() }

func (b *spooledBackend) PurgeProjectMetrics(ctx context.Context, projectID string) error {
	b.deliveryMu.Lock()
	defer b.deliveryMu.Unlock()
	if err := b.metrics.PurgeProjectMetrics(ctx, projectID); err != nil {
		return err
	}
	return b.spool.purge(func(p MetricPoint) bool { return p.ProjectID == projectID })
}

func (b *spooledBackend) PurgeRunMetrics(ctx context.Context, projectID string, runIDs []string) error {
	b.deliveryMu.Lock()
	defer b.deliveryMu.Unlock()
	if err := b.metrics.PurgeRunMetrics(ctx, projectID, runIDs); err != nil {
		return err
	}
	return b.spool.purge(func(p MetricPoint) bool { return p.ProjectID == projectID && slices.Contains(runIDs, p.RunID) })
}

func (b *spooledBackend) setError(err error) {
	b.mu.Lock()
	wasDegraded := b.lastErr != nil
	b.lastErr = err
	b.errGen++
	b.mu.Unlock()
	if err != nil && !wasDegraded {
		slog.Warn("statistics delivery degraded", "reason", publicStatsError(err))
	}
	if err == nil && wasDegraded {
		slog.Info("statistics delivery recovered")
	}
}

func (b *spooledBackend) errorGeneration() uint64 {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.errGen
}

// clearErrorIfGeneration applies a successful flush only when no newer
// operation has reported an error since that flush began.
func (b *spooledBackend) clearErrorIfGeneration(generation uint64) {
	b.mu.Lock()
	if b.errGen != generation {
		b.mu.Unlock()
		return
	}
	wasDegraded := b.lastErr != nil
	b.lastErr = nil
	b.mu.Unlock()
	if wasDegraded {
		slog.Info("statistics delivery recovered")
	}
}

func (b *spooledBackend) health() Health {
	b.mu.RLock()
	err := b.lastErr
	b.mu.RUnlock()
	b.spool.mu.Lock()
	pending := b.spool.bytes
	b.spool.mu.Unlock()
	h := Health{Healthy: err == nil, Degraded: err != nil || pending > 0, PendingBytes: pending}
	if err != nil {
		h.LastError = publicStatsError(err)
	}
	return h
}

func publicStatsError(err error) string {
	if errors.Is(err, ErrSpoolFull) {
		return "statistics spool is full"
	}
	return "statistics backend unavailable"
}

func matchMetric(point MetricPoint, q MetricQuery) bool {
	after, err := MetricIDFromCursor(q.Cursor, q)
	if err != nil || point.ID <= after || point.ProjectID != q.ProjectID || point.RunID != q.RunID || (q.StepName != "" && point.StepName != q.StepName) ||
		(!q.Since.IsZero() && point.Ts.Before(q.Since)) || (!q.Until.IsZero() && point.Ts.After(q.Until)) {
		return false
	}
	if len(q.Keys) == 0 {
		return true
	}
	for _, key := range q.Keys {
		if key == point.Key {
			return true
		}
	}
	return false
}

func metricPageFrom(points []MetricPoint, query MetricQuery) MetricPage {
	limit := NormalizeLimit(query.Limit)
	page := MetricPage{Points: points}
	if len(points) > limit {
		page.Points = points[:limit]
		page.NextCursor = CursorForMetricQuery(page.Points[limit-1].ID, query)
	}
	return page
}

func metricDedupKey(point MetricPoint) string {
	if point.EventID != "" {
		return "event:" + point.EventID
	}
	return "id:" + strconv.FormatInt(point.ID, 10)
}
