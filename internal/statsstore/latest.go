package statsstore

import (
	"cmp"
	"context"
	"slices"
)

// LatestMetrics returns the last recorded point per (step, key) in record
// order. Keep only the current page and one observation per series. The
// backend's cursor orders writes even when timestamps tie or arrive late.
func LatestMetrics(ctx context.Context, backend MetricBackend, query MetricQuery) ([]MetricPoint, error) {
	if backend == nil {
		return []MetricPoint{}, nil
	}
	type series struct{ step, key string }
	latest := make(map[series]MetricPoint)
	query.Limit = MaxPageLimit
	for {
		page, err := backend.QueryMetrics(ctx, query)
		if err != nil {
			return nil, err
		}
		if page.partialErr != nil {
			return nil, page.partialErr
		}
		for _, p := range page.Points {
			latest[series{p.StepName, p.Key}] = p
		}
		if page.NextCursor == "" {
			break
		}
		query.Cursor = page.NextCursor
	}
	points := make([]MetricPoint, 0, len(latest))
	for _, p := range latest {
		points = append(points, p)
	}
	slices.SortFunc(points, func(a, b MetricPoint) int { return cmp.Compare(a.ID, b.ID) })
	return points, nil
}
