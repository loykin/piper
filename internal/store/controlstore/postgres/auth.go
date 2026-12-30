package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/loykin/dbstore"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"
	"github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/store"
)

// ── UserRepository ───────────────────────────────────────────────────────────

const userColumns = `id, username, password_hash, system_admin, disabled, pending, must_change_password, created_at, updated_at`

type userRepo struct{ sqlxadapter.Source }

func NewUserRepo(exec *dbstore.Executor[*sqlx.DB], source string) auth.UserRepository {
	return &userRepo{Source: sqlxadapter.NewSource(source, exec)}
}

func (r *userRepo) Create(ctx context.Context, u *auth.User) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`INSERT INTO users (` + userColumns + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		_, err := db.ExecContext(ctx, q, u.ID, u.Username, u.PasswordHash, u.SystemAdmin, u.Disabled, u.Pending, u.MustChangePassword, u.CreatedAt, u.UpdatedAt)
		if store.IsUniqueViolation(err) {
			return security.ErrUsernameTaken
		}
		return err
	})
}

func (r *userRepo) GetByID(ctx context.Context, id string) (*auth.User, error) {
	var u auth.User
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT ` + userColumns + ` FROM users WHERE id=?`)
		return db.GetContext(ctx, &u, q, id)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *userRepo) GetByUsername(ctx context.Context, username string) (*auth.User, error) {
	var u auth.User
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT ` + userColumns + ` FROM users WHERE username=?`)
		return db.GetContext(ctx, &u, q, username)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *userRepo) List(ctx context.Context, limit, offset int) ([]*auth.User, error) {
	query := `SELECT ` + userColumns + ` FROM users ORDER BY pending DESC, created_at DESC, id`
	var args []any
	if limit > 0 {
		query += " LIMIT ? OFFSET ?"
		args = append(args, limit, offset)
	}
	var out []*auth.User
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.SelectContext(ctx, &out, db.Rebind(query), args...)
	})
	if out == nil {
		out = []*auth.User{}
	}
	return out, err
}

func (r *userRepo) Count(ctx context.Context) (int, error) {
	var count int
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.GetContext(ctx, &count, `SELECT COUNT(*) FROM users`)
	})
	return count, err
}

func (r *userRepo) CountPending(ctx context.Context) (int, error) {
	var count int
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.GetContext(ctx, &count, `SELECT COUNT(*) FROM users WHERE pending`)
	})
	return count, err
}

func (r *userRepo) Update(ctx context.Context, u *auth.User) error {
	u.UpdatedAt = time.Now().UTC()
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`UPDATE users SET username=?, password_hash=?, system_admin=?, disabled=?, pending=?, must_change_password=?, updated_at=? WHERE id=?`)
		_, err := db.ExecContext(ctx, q, u.Username, u.PasswordHash, u.SystemAdmin, u.Disabled, u.Pending, u.MustChangePassword, u.UpdatedAt, u.ID)
		return err
	})
}

func (r *userRepo) Delete(ctx context.Context, id string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`DELETE FROM users WHERE id=?`)
		_, err := db.ExecContext(ctx, q, id)
		return err
	})
}

// ── MemberRepository ─────────────────────────────────────────────────────────

type memberRepo struct{ sqlxadapter.Source }

func NewMemberRepo(exec *dbstore.Executor[*sqlx.DB], source string) security.ProjectMemberRepository {
	return &memberRepo{Source: sqlxadapter.NewSource(source, exec)}
}

func (r *memberRepo) Add(ctx context.Context, m *security.ProjectMember) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`INSERT INTO project_members (project_id, user_id, role, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`)
		_, err := db.ExecContext(ctx, q, m.ProjectID, m.UserID, m.Role, m.CreatedAt, m.UpdatedAt)
		if store.IsUniqueViolation(err) {
			return security.ErrMemberExists
		}
		return err
	})
}

func (r *memberRepo) Get(ctx context.Context, projectID, userID string) (*security.ProjectMember, error) {
	var m security.ProjectMember
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT project_id, user_id, role, created_at, updated_at FROM project_members WHERE project_id=? AND user_id=?`)
		return db.GetContext(ctx, &m, q, projectID, userID)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (r *memberRepo) ListByUser(ctx context.Context, userID string) ([]*security.ProjectMember, error) {
	var out []*security.ProjectMember
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT project_id, user_id, role, created_at, updated_at FROM project_members WHERE user_id=?`)
		return db.SelectContext(ctx, &out, q, userID)
	})
	return out, err
}

func (r *memberRepo) ListByProject(ctx context.Context, projectID string, limit, offset int) ([]*security.ProjectMember, error) {
	query := `SELECT project_id, user_id, role, created_at, updated_at FROM project_members WHERE project_id=? ORDER BY user_id`
	args := []any{projectID}
	if limit > 0 {
		query += " LIMIT ? OFFSET ?"
		args = append(args, limit, offset)
	}
	var out []*security.ProjectMember
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.SelectContext(ctx, &out, db.Rebind(query), args...)
	})
	return out, err
}

func (r *memberRepo) CountByProject(ctx context.Context, projectID string) (int, error) {
	var count int
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT COUNT(*) FROM project_members WHERE project_id=?`)
		return db.GetContext(ctx, &count, q, projectID)
	})
	return count, err
}

func (r *memberRepo) Update(ctx context.Context, m *security.ProjectMember) error {
	m.UpdatedAt = time.Now().UTC()
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`UPDATE project_members SET role=?, updated_at=? WHERE project_id=? AND user_id=?`)
		_, err := db.ExecContext(ctx, q, m.Role, m.UpdatedAt, m.ProjectID, m.UserID)
		return err
	})
}

func (r *memberRepo) Remove(ctx context.Context, projectID, userID string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`DELETE FROM project_members WHERE project_id=? AND user_id=?`)
		_, err := db.ExecContext(ctx, q, projectID, userID)
		return err
	})
}

// ── SessionRepository ────────────────────────────────────────────────────────

type sessionRepo struct{ sqlxadapter.Source }

func NewSessionRepo(exec *dbstore.Executor[*sqlx.DB], source string) auth.SessionRepository {
	return &sessionRepo{Source: sqlxadapter.NewSource(source, exec)}
}

func (r *sessionRepo) Create(ctx context.Context, s *auth.Session) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`INSERT INTO auth_sessions (id, user_id, refresh_token_hash, expires_at, created_at) VALUES (?, ?, ?, ?, ?)`)
		_, err := db.ExecContext(ctx, q, s.ID, s.UserID, s.RefreshTokenHash, s.ExpiresAt, s.CreatedAt)
		return err
	})
}

func (r *sessionRepo) GetByTokenHash(ctx context.Context, hash string) (*auth.Session, error) {
	var s auth.Session
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT id, user_id, refresh_token_hash, expires_at, revoked_at, created_at FROM auth_sessions WHERE refresh_token_hash=?`)
		return db.GetContext(ctx, &s, q, hash)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *sessionRepo) ExpireBy(ctx context.Context, id string, at time.Time) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`UPDATE auth_sessions SET expires_at=? WHERE id=? AND expires_at > ?`)
		_, err := db.ExecContext(ctx, q, at, id, at)
		return err
	})
}

func (r *sessionRepo) Revoke(ctx context.Context, s *auth.Session, at time.Time) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`UPDATE auth_sessions SET revoked_at=? WHERE revoked_at IS NULL AND (id=? OR (user_id=? AND expires_at <= ?))`)
		_, err := db.ExecContext(ctx, q, at, s.ID, s.UserID, at.Add(auth.RotationOverlap))
		return err
	})
}

func (r *sessionRepo) RevokeAll(ctx context.Context, userID string) error {
	now := time.Now().UTC()
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`UPDATE auth_sessions SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL`)
		_, err := db.ExecContext(ctx, q, now, userID)
		return err
	})
}

func (r *sessionRepo) DeleteExpired(ctx context.Context) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`DELETE FROM auth_sessions WHERE expires_at < ?`)
		_, err := db.ExecContext(ctx, q, time.Now().UTC())
		return err
	})
}

func (r *sessionRepo) RecordLoginAttempt(ctx context.Context, attempt *auth.LoginAttempt) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`INSERT INTO login_history (id, user_id, username, success, failure_reason, attempted_at) VALUES (?, ?, ?, ?, ?, ?)`)
		_, err := db.ExecContext(ctx, q,
			attempt.ID, attempt.UserID, attempt.Username, attempt.Success, attempt.FailureReason, attempt.AttemptedAt)
		return err
	})
}

// ── AgentTokenRepository ─────────────────────────────────────────────────────

type agentTokenRepo struct{ sqlxadapter.Source }

func NewAgentTokenRepo(exec *dbstore.Executor[*sqlx.DB], source string) auth.AgentTokenRepository {
	return &agentTokenRepo{Source: sqlxadapter.NewSource(source, exec)}
}

const agentTokenColumns = `id, project_id, user_id, name, role, token_hash, display_prefix, created_at, expires_at, last_used_at`

func (r *agentTokenRepo) Create(ctx context.Context, t *auth.AgentToken) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`INSERT INTO agent_tokens (` + agentTokenColumns + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		_, err := db.ExecContext(ctx, q, t.ID, t.ProjectID, t.UserID, t.Name, t.Role, t.TokenHash, t.DisplayPrefix, t.CreatedAt, t.ExpiresAt, t.LastUsedAt)
		if store.IsUniqueViolation(err) {
			// (project_id, user_id, name) is the one unique key a caller
			// can repeat; the id and the hash are random.
			return security.ErrAgentTokenNameTaken
		}
		return err
	})
}

func (r *agentTokenRepo) getOne(ctx context.Context, where string, args ...any) (*auth.AgentToken, error) {
	var t auth.AgentToken
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.GetContext(ctx, &t, db.Rebind(`SELECT `+agentTokenColumns+` FROM agent_tokens WHERE `+where), args...)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (r *agentTokenRepo) GetByHash(ctx context.Context, hash string) (*auth.AgentToken, error) {
	return r.getOne(ctx, `token_hash=?`, hash)
}

func (r *agentTokenRepo) Get(ctx context.Context, projectID, id string) (*auth.AgentToken, error) {
	return r.getOne(ctx, `project_id=? AND id=?`, projectID, id)
}

func (r *agentTokenRepo) List(ctx context.Context, projectID, userID string) ([]*auth.AgentToken, error) {
	query := `SELECT ` + agentTokenColumns + ` FROM agent_tokens WHERE project_id=?`
	args := []any{projectID}
	if userID != "" {
		query += ` AND user_id=?`
		args = append(args, userID)
	}
	query += ` ORDER BY created_at DESC, id`
	out := []*auth.AgentToken{}
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.SelectContext(ctx, &out, db.Rebind(query), args...)
	})
	return out, err
}

func (r *agentTokenRepo) Delete(ctx context.Context, projectID, id string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.ExecContext(ctx, db.Rebind(`DELETE FROM agent_tokens WHERE project_id=? AND id=?`), projectID, id)
		return err
	})
}

func (r *agentTokenRepo) TouchLastUsed(ctx context.Context, id string, at, staleBefore time.Time) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.ExecContext(ctx,
			db.Rebind(`UPDATE agent_tokens SET last_used_at=? WHERE id=? AND (last_used_at IS NULL OR last_used_at < ?)`),
			at, id, staleBefore)
		return err
	})
}
