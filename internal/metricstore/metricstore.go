// Package metricstore is the built-in "database" backend of
// internal/statsstore: it keeps run metrics in the run_metrics table of Piper's
// primary database (SQLite or PostgreSQL). It is the backend a statsstore.Store
// falls back to when stats.metrics.url is not configured.
//
// Redaction is not done here: the App's write path redacts every metric key
// before it reaches any statistics backend.
package metricstore

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/loykin/dbstore"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"
	"github.com/loykin/piper/internal/statsstore"
)

// DB stores metrics in the primary database through the shared
// dbstore executor, so its writes follow the same concurrency policy as every
// other repository.
type DB struct {
	exec   *dbstore.Executor[*sqlx.DB]
	source string
	driver string
}

// New returns the database statistics backend for exec, whose database is
// driver ("sqlite" or "postgres"). Queries are written with ? placeholders and
// rebound for the executor's driver.
func New(exec *dbstore.Executor[*sqlx.DB], source, driver string) *DB {
	return &DB{exec: exec, source: source, driver: driver}
}

var _ statsstore.MetricBackend = (*DB)(nil)

// Capabilities describes what the database backend supports.
func (s *DB) Capabilities() statsstore.Capabilities {
	return statsstore.Capabilities{TimeRange: true, MetricKeyFilter: true, MetricsBackend: s.driver}
}

func (s *DB) AppendMetrics(ctx context.Context, points []statsstore.MetricPoint) error {
	if len(points) == 0 {
		return nil
	}
	return sqlxadapter.RunTx(s.exec, ctx, s.source, func(ctx context.Context, tx *sqlx.Tx) error {
		stmt, err := tx.PrepareContext(ctx, tx.Rebind(
			`INSERT INTO run_metrics (event_id, project_id, run_id, step_name, key, value, recorded_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT (event_id) WHERE event_id <> '' DO NOTHING`))
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		for _, m := range points {
			eventID := m.EventID
			if eventID == "" {
				eventID = uuid.NewString()
			}
			if _, err := stmt.ExecContext(ctx, eventID, m.ProjectID, m.RunID, m.StepName, m.Key, m.Value, m.Ts.UTC()); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *DB) QueryMetrics(ctx context.Context, query statsstore.MetricQuery) (statsstore.MetricPage, error) {
	afterID, err := statsstore.MetricIDFromCursor(query.Cursor, query)
	if err != nil {
		return statsstore.MetricPage{}, err
	}
	limit := statsstore.NormalizeLimit(query.Limit)
	sqlQuery := `SELECT id, event_id, project_id, run_id, step_name, key, value, recorded_at
		FROM run_metrics WHERE project_id=? AND run_id=? AND id>?`
	args := []any{query.ProjectID, query.RunID, afterID}
	if query.StepName != "" {
		sqlQuery += ` AND step_name=?`
		args = append(args, query.StepName)
	}
	if len(query.Keys) > 0 {
		sqlQuery += ` AND key IN (?)`
		args = append(args, query.Keys)
	}
	if !query.Since.IsZero() {
		sqlQuery += ` AND recorded_at>=?`
		args = append(args, query.Since.UTC())
	}
	if !query.Until.IsZero() {
		sqlQuery += ` AND recorded_at<=?`
		args = append(args, query.Until.UTC())
	}
	sqlQuery += ` ORDER BY id ASC LIMIT ?`
	args = append(args, limit+1)
	sqlQuery, args, err = sqlx.In(sqlQuery, args...)
	if err != nil {
		return statsstore.MetricPage{}, err
	}

	page := statsstore.MetricPage{Points: []statsstore.MetricPoint{}}
	err = s.exec.Run(ctx, s.source, func(ctx context.Context, db *sqlx.DB) error {
		rows, err := db.QueryContext(ctx, db.Rebind(sqlQuery), args...)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var point statsstore.MetricPoint
			if err := rows.Scan(&point.ID, &point.EventID, &point.ProjectID, &point.RunID, &point.StepName, &point.Key, &point.Value, &point.Ts); err != nil {
				return err
			}
			page.Points = append(page.Points, point)
		}
		return rows.Err()
	})
	if err != nil {
		return statsstore.MetricPage{}, err
	}
	if len(page.Points) > limit {
		page.Points = page.Points[:limit]
		page.NextCursor = statsstore.CursorForMetricQuery(page.Points[len(page.Points)-1].ID, query)
	}
	return page, nil
}

func (s *DB) PurgeProjectMetrics(ctx context.Context, projectID string) error {
	return sqlxadapter.RunTx(s.exec, ctx, s.source, func(ctx context.Context, tx *sqlx.Tx) error {
		_, err := tx.ExecContext(ctx, tx.Rebind("DELETE FROM run_metrics WHERE project_id=?"), projectID)
		return err
	})
}

func (s *DB) PurgeRunMetrics(ctx context.Context, projectID string, runIDs []string) error {
	return s.exec.Run(ctx, s.source, func(ctx context.Context, db *sqlx.DB) error {
		query, args, err := sqlx.In("DELETE FROM run_metrics WHERE project_id=? AND run_id IN (?)", projectID, runIDs)
		if err != nil {
			return err
		}
		_, err = db.ExecContext(ctx, db.Rebind(query), args...)
		return err
	})
}

// SweepMetrics deletes up to limit metric rows older than before, by the rows'
// own timestamp only, also of runs that are there.
func (s *DB) SweepMetrics(ctx context.Context, before time.Time, limit int) (int64, error) {
	const query = `DELETE FROM run_metrics WHERE id IN (SELECT id FROM run_metrics WHERE recorded_at < ? ORDER BY recorded_at, id LIMIT ?)`
	if limit <= 0 {
		return 0, nil
	}
	var deleted int64
	err := s.exec.Run(ctx, s.source, func(ctx context.Context, db *sqlx.DB) error {
		result, err := db.ExecContext(ctx, db.Rebind(query), before.UTC(), limit)
		if err != nil {
			return err
		}
		deleted, err = result.RowsAffected()
		return err
	})
	return deleted, err
}
