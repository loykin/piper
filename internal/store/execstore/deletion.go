package execstore

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"

	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/store"
)

// cond is a condition on a row of runs, with its arguments.
type cond struct {
	sql  string
	args []any
}

func (c cond) and(o cond) cond {
	return cond{c.sql + " AND " + o.sql, append(slices.Clone(c.args), o.args...)}
}

// ended is every run that can be deleted at all.
const ended = "status<>'running' AND ended_at IS NOT NULL"

// newestSuccess is the run a deployment of "latest" takes: the last successful
// one of its pipeline (runRepo.GetLatestSuccessful).
const newestSuccess = `(status='success' AND NOT EXISTS (SELECT 1 FROM runs n WHERE n.project_id=runs.project_id AND n.pipeline_name=runs.pipeline_name
	AND n.status='success' AND (n.started_at>runs.started_at OR (n.started_at=runs.started_at AND n.id>runs.id))))`

// holds is every reason for which a run is never deleted, in the order in which
// one is told: someone marked it Keep, a table of runTables needs it, or it is
// the newest success of its pipeline.
func holds() []struct{ by, sql string } {
	var used []string
	for table, t := range runTables {
		if t.use == holdsRun {
			used = append(used, "EXISTS (SELECT 1 FROM "+table+" h WHERE h.project_id=runs.project_id AND h."+t.column+"=runs.id)")
		}
	}
	slices.Sort(used)
	return []struct{ by, sql string }{{run.HeldByKeep, "keep"}, {run.HeldByUse, "(" + strings.Join(used, " OR ") + ")"}, {run.HeldByNewest, newestSuccess}}
}

func held() string {
	var parts []string
	for _, h := range holds() {
		parts = append(parts, h.sql)
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

// heldBy is the column that names the first reason, "" for none.
func heldBy() string {
	out := "CASE"
	for _, h := range holds() {
		out += " WHEN " + h.sql + " THEN '" + h.by + "'"
	}
	return out + " ELSE '' END"
}

// wholeDue is the runs due with all they have, filesDue those that only lose
// their files.
func wholeDue(due run.Due) cond {
	if due.Runs.IsZero() {
		return cond{sql: "1=0"}
	}
	return cond{"(deletion<>'run' AND " + ended + " AND ended_at<?)", []any{due.Runs.UTC()}}
}

func filesDue(due run.Due) cond {
	if due.Files.IsZero() {
		return cond{sql: "1=0"}
	}
	return cond{"(deletion='' AND " + ended + " AND ended_at<?)", []any{due.Files.UTC()}}
}

// eitherDue is both.
func eitherDue(due run.Due) cond {
	whole, files := wholeDue(due), filesDue(due)
	return cond{"(" + whole.sql + " OR " + files.sql + ")", append(slices.Clone(whole.args), files.args...)}
}

// CountDue counts what MarkDue would mark now, and what it would not because it
// is held.
func (r *Repos) CountDue(ctx context.Context, projectID string, due run.Due) (run.DueCount, error) {
	var out run.DueCount
	whole := wholeDue(due)
	which := cond{"project_id=?", []any{projectID}}.and(eitherDue(due))
	err := r.Executor().Run(ctx, store.PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
		var counts []struct {
			Whole  bool   `db:"whole"`
			HeldBy string `db:"held_by"`
			N      int    `db:"n"`
		}
		if err := db.SelectContext(ctx, &counts, db.Rebind(`SELECT whole, held_by, COUNT(*) AS n FROM (SELECT CASE WHEN `+whole.sql+` THEN TRUE ELSE FALSE END AS whole, `+heldBy()+` AS held_by
			FROM runs WHERE `+which.sql+`) due GROUP BY whole, held_by`), slices.Concat(whole.args, which.args)...); err != nil {
			return err
		}
		for _, c := range counts {
			switch {
			case c.HeldBy == run.HeldByKeep:
				out.Kept.Keep += c.N
			case c.HeldBy == run.HeldByUse:
				out.Kept.InUse += c.N
			case c.HeldBy == run.HeldByNewest:
				out.Kept.Newest += c.N
			case c.Whole:
				out.Runs += c.N
			default:
				out.Files += c.N
			}
		}
		if out.Runs+out.Files == 0 {
			return nil
		}
		out.Oldest = new(time.Time)
		return db.GetContext(ctx, out.Oldest, db.Rebind(`SELECT ended_at FROM runs WHERE `+which.sql+` AND NOT `+held()+` ORDER BY ended_at LIMIT 1`), which.args...)
	})
	return out, err
}

// HeldBy says why the run is never deleted (run.HeldBy*), "" when it may be.
func (r *Repos) HeldBy(ctx context.Context, projectID, id string) (string, error) {
	var by string
	err := r.Executor().Run(ctx, store.PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
		err := db.GetContext(ctx, &by, db.Rebind(`SELECT `+heldBy()+` FROM runs WHERE project_id=? AND id=?`), projectID, id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	return by, err
}

// MarkDue marks up to limit runs of the project that are due and not held, the
// oldest first, and returns how many. Only a mark deletes: see run.Deletion.
func (r *Repos) MarkDue(ctx context.Context, projectID string, due run.Due, limit int) (int, error) {
	return r.mark(ctx, projectID, wholeDue(due), eitherDue(due), limit)
}

// MarkOver marks up to limit runs of a schedule beyond the newest keep that
// ended and are not held. One marked Keep takes none of the places.
func (r *Repos) MarkOver(ctx context.Context, projectID, scheduleID string, keep, limit int) (int, error) {
	over := cond{`(deletion<>'run' AND id IN (SELECT o.id FROM runs o WHERE o.project_id=? AND o.schedule_id=? AND o.status<>'running' AND o.ended_at IS NOT NULL AND NOT o.keep
		ORDER BY o.started_at DESC, o.id DESC LIMIT 1000000000 OFFSET ?))`, []any{projectID, scheduleID, keep}}
	return r.mark(ctx, projectID, over, over, limit)
}

// mark moves the runs of which are not held on to 'run' where whole, else to
// 'files'. Whoever starts to use a run locks its row and sees the mark
// (runsql.Use), so a run is never both marked and in use. PostgreSQL needs the two
// statements for that: the second sees what was committed while the first
// waited for its locks. SQLite has one connection.
func (r *Repos) mark(ctx context.Context, projectID string, whole, which cond, limit int) (int, error) {
	which = cond{"project_id=?", []any{projectID}}.and(which)
	which.sql += " AND NOT " + held()
	lock := ""
	if r.Driver() == "postgres" {
		lock = " FOR UPDATE SKIP LOCKED"
	}
	var marked int64
	err := sqlxadapter.RunTx(r.Executor(), ctx, store.PrimarySource, func(ctx context.Context, tx *sqlx.Tx) error {
		var ids []string
		if err := tx.SelectContext(ctx, &ids, tx.Rebind(`SELECT id FROM runs WHERE `+which.sql+` ORDER BY ended_at, id LIMIT ?`+lock), append(slices.Clone(which.args), limit)...); err != nil || len(ids) == 0 {
			return err
		}
		query, args, err := sqlx.In(`UPDATE runs SET deletion=CASE WHEN `+whole.sql+` THEN 'run' ELSE 'files' END WHERE id IN (?) AND `+which.sql,
			slices.Concat(whole.args, []any{ids}, which.args)...)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, tx.Rebind(query), args...)
		if err != nil {
			return err
		}
		marked, err = res.RowsAffected()
		return err
	})
	return int(marked), err
}

// Deleting returns up to limit runs of the project that have something left to
// delete, in the order of their ids, after the id after.
func (r *Repos) Deleting(ctx context.Context, projectID, after string, limit int) ([]run.Deleting, error) {
	var out []run.Deleting
	err := r.Executor().Run(ctx, store.PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
		return db.SelectContext(ctx, &out, db.Rebind(`SELECT id, deletion FROM runs WHERE project_id=? AND deletion IN ('files', 'run') AND id>? ORDER BY id LIMIT ?`), projectID, after, limit)
	})
	return out, err
}

// FilesDeleted records that a run marked 'files' has none any more.
func (r *Repos) FilesDeleted(ctx context.Context, projectID, id string, at time.Time) error {
	return r.Executor().Run(ctx, store.PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.ExecContext(ctx, db.Rebind(`UPDATE runs SET deletion='files_done', files_deleted_at=? WHERE project_id=? AND id=? AND deletion='files'`), at.UTC(), projectID, id)
		return err
	})
}

// metricsBatch is how many metrics one statement deletes. A run can have a million,
// and a SQLite file has one connection: in one statement they would stop the
// whole server for seconds.
const metricsBatch = 1000

// deleteMetrics deletes the metrics that match where, in batches.
func (r *Repos) deleteMetrics(ctx context.Context, where string, args ...any) error {
	for {
		var n int64
		err := r.Executor().Run(ctx, store.PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
			res, err := db.ExecContext(ctx, db.Rebind(`DELETE FROM run_metrics WHERE id IN (SELECT id FROM run_metrics WHERE `+where+` LIMIT ?)`), append(slices.Clone(args), metricsBatch)...)
			if err != nil {
				return err
			}
			n, err = res.RowsAffected()
			return err
		})
		if err != nil || n < metricsBatch {
			return err
		}
	}
}

// DeleteProject removes the project's row, with which its other rows go, after
// its metrics.
func (r *Repos) DeleteProject(ctx context.Context, projectID string) error {
	if err := r.deleteMetrics(ctx, `project_id=?`, projectID); err != nil {
		return err
	}
	return r.Project.Delete(ctx, projectID)
}

// DeleteRun removes a run marked 'run': its metrics, then its row and the others
// that are part of it, in one transaction. That is the last step: until then the
// row says what is left.
func (r *Repos) DeleteRun(ctx context.Context, projectID, id string) error {
	if err := r.deleteMetrics(ctx, `project_id=? AND run_id=? AND EXISTS (SELECT 1 FROM runs WHERE project_id=? AND id=? AND deletion='run')`, projectID, id, projectID, id); err != nil {
		return err
	}
	return sqlxadapter.RunTx(r.Executor(), ctx, store.PrimarySource, func(ctx context.Context, tx *sqlx.Tx) error {
		res, err := tx.ExecContext(ctx, tx.Rebind(`DELETE FROM runs WHERE project_id=? AND id=? AND deletion='run'`), projectID, id)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		for table, t := range runTables {
			if t.use != partOfRun {
				continue
			}
			if _, err := tx.ExecContext(ctx, tx.Rebind(`DELETE FROM `+table+` WHERE project_id=? AND `+t.column+`=?`), projectID, id); err != nil {
				return err
			}
		}
		return nil
	})
}
