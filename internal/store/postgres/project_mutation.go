package postgres

import (
	"context"
	"fmt"

	"github.com/jmoiron/sqlx"
	"github.com/loykin/dbstore"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"
	"github.com/loykin/piper/internal/projectclient"
)

type projectMutationRepo struct{ sqlxadapter.Source }

func NewProjectMutationRepo(exec *dbstore.Executor[*sqlx.DB], source string) projectclient.MutationRepository {
	return &projectMutationRepo{sqlxadapter.NewSource(source, exec)}
}
func (r *projectMutationRepo) Claim(ctx context.Context, v *projectclient.Mutation) (out *projectclient.Mutation, claimed bool, err error) {
	out = &projectclient.Mutation{}
	err = r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		if _, e := db.ExecContext(ctx, db.Rebind(`DELETE FROM project_mutations WHERE created_at<?`), v.CreatedAt.Add(-projectclient.MutationRetention)); e != nil {
			return e
		}
		res, e := db.NamedExecContext(ctx, `INSERT INTO project_mutations (project_id,idempotency_key,request_hash,operation_id,response_status,response_headers,response_body,completed,created_at) VALUES (:project_id,:idempotency_key,:request_hash,:operation_id,:response_status,:response_headers,:response_body,:completed,:created_at) ON CONFLICT(project_id,idempotency_key) DO NOTHING`, v)
		if e != nil {
			return e
		}
		n, e := res.RowsAffected()
		if e != nil {
			return e
		}
		if n == 1 {
			claimed = true
			*out = *v
			return nil
		}
		reclaimRes, e := db.ExecContext(ctx, db.Rebind(`UPDATE project_mutations SET created_at=? WHERE project_id=? AND idempotency_key=? AND request_hash=? AND completed=FALSE AND created_at<?`),
			v.CreatedAt, v.ProjectID, v.Key, v.RequestHash, v.CreatedAt.Add(-projectclient.StaleClaimWindow))
		if e != nil {
			return e
		}
		reclaimed, e := reclaimRes.RowsAffected()
		if e != nil {
			return e
		}
		claimed = reclaimed == 1
		return db.GetContext(ctx, out, db.Rebind(`SELECT project_id,idempotency_key,request_hash,operation_id,response_status,response_headers,response_body,completed,created_at FROM project_mutations WHERE project_id=? AND idempotency_key=?`), v.ProjectID, v.Key)
	})
	return
}
func (r *projectMutationRepo) Complete(ctx context.Context, v *projectclient.Mutation) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		result, err := db.NamedExecContext(ctx, `UPDATE project_mutations SET response_status=:response_status,response_headers=:response_headers,response_body=:response_body,completed=TRUE WHERE project_id=:project_id AND idempotency_key=:idempotency_key AND request_hash=:request_hash`, v)
		if err != nil {
			return err
		}
		updated, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if updated != 1 {
			return fmt.Errorf("complete project mutation: updated %d rows", updated)
		}
		return nil
	})
}
