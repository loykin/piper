package run

import (
	"cmp"
	"context"
	"slices"

	"golang.org/x/sync/errgroup"

	"github.com/loykin/piper/internal/statsstore"
)

// latestMetrics reads the latest values of each run, in the order of runs. The
// backend has no query over runs, so a few are read at the same time.
func latestMetrics(ctx context.Context, backend statsstore.MetricBackend, runs []*Run, query statsstore.MetricQuery) ([][]statsstore.MetricPoint, error) {
	out := make([][]statsstore.MetricPoint, len(runs))
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(8)
	for i, run := range runs {
		query := query
		query.RunID = run.ID
		group.Go(func() (err error) {
			out[i], err = statsstore.LatestMetrics(ctx, backend, query)
			return err
		})
	}
	return out, group.Wait()
}

// sortByLatestMetric ranks one step/key, with missing observations always
// last and run ID as a stable tiebreaker for offset pagination.
func sortByLatestMetric(ctx context.Context, backend statsstore.MetricBackend, runs []*Run, query statsstore.MetricQuery, ascending bool) error {
	values := make(map[string]float64, len(runs))
	latest, err := latestMetrics(ctx, backend, runs, query)
	if err != nil {
		return err
	}
	for i, points := range latest {
		if len(points) > 0 {
			values[runs[i].ID] = points[0].Value
		}
	}
	slices.SortFunc(runs, func(a, b *Run) int {
		av, aok := values[a.ID]
		bv, bok := values[b.ID]
		if aok != bok {
			if aok {
				return -1
			}
			return 1
		}
		order := cmp.Or(cmp.Compare(av, bv), cmp.Compare(a.ID, b.ID))
		if ascending {
			return order
		}
		return -order
	})
	return nil
}
