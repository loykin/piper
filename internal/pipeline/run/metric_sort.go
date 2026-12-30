package run

import (
	"cmp"
	"context"
	"slices"

	"github.com/loykin/piper/internal/statsstore"
)

// sortByLatestMetric ranks one step/key, with missing observations always
// last and run ID as a stable tiebreaker for offset pagination.
func sortByLatestMetric(ctx context.Context, backend statsstore.MetricBackend, runs []*Run, query statsstore.MetricQuery, ascending bool) error {
	values := make(map[string]float64, len(runs))
	for _, run := range runs {
		query.RunID = run.ID
		points, err := statsstore.LatestMetrics(ctx, backend, query)
		if err != nil {
			return err
		}
		if len(points) > 0 {
			values[run.ID] = points[0].Value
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
