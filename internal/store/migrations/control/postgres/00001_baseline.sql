-- +goose Up
-- Control-plane baseline (docs/design/control-execution-split.md §2): the
-- project directory, users, sessions, memberships and the federation
-- directory. No table here references an execution-plane table, so this set
-- and the execution set can share one Postgres database.

CREATE TABLE project_directory (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    description     TEXT NOT NULL DEFAULT '',
    owner_member_id TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL,
    updated_at      TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_project_directory_owner_member ON project_directory(owner_member_id);

CREATE TABLE users (
    id            TEXT PRIMARY KEY,
    username      TEXT UNIQUE NOT NULL,
    password_hash TEXT NOT NULL,
    system_admin  BOOLEAN NOT NULL DEFAULT FALSE,
    disabled      BOOLEAN NOT NULL DEFAULT FALSE,
    created_at    TIMESTAMPTZ NOT NULL,
    updated_at    TIMESTAMPTZ NOT NULL
);

CREATE TABLE project_members (
    project_id TEXT NOT NULL REFERENCES project_directory(id) ON DELETE CASCADE,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role       TEXT NOT NULL CHECK (role IN ('viewer', 'member', 'admin')),
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (project_id, user_id)
);
CREATE INDEX idx_project_members_user ON project_members(user_id);

CREATE TABLE auth_sessions (
    id                 TEXT PRIMARY KEY,
    user_id            TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    refresh_token_hash TEXT UNIQUE NOT NULL,
    expires_at         TIMESTAMPTZ NOT NULL,
    revoked_at         TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL,
    last_used_at       TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_auth_sessions_user ON auth_sessions(user_id);

-- An agent token belongs to one membership and goes with it
-- (docs/design/mcp-access-tokens.md). The secret is stored only as its
-- SHA-256 hash; role is a ceiling applied at each use.
CREATE TABLE agent_tokens (
    id             TEXT PRIMARY KEY,
    project_id     TEXT NOT NULL,
    user_id        TEXT NOT NULL,
    name           TEXT NOT NULL,
    role           TEXT NOT NULL CHECK (role IN ('viewer', 'member', 'admin')),
    token_hash     TEXT UNIQUE NOT NULL,
    display_prefix TEXT NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL,
    expires_at     TIMESTAMPTZ NOT NULL,
    last_used_at   TIMESTAMPTZ,
    UNIQUE (project_id, user_id, name),
    FOREIGN KEY (project_id, user_id)
        REFERENCES project_members(project_id, user_id) ON DELETE CASCADE
);

CREATE TABLE login_history (
    id             TEXT PRIMARY KEY,
    user_id        TEXT NOT NULL DEFAULT '',
    username       TEXT NOT NULL,
    success        BOOLEAN NOT NULL DEFAULT FALSE,
    failure_reason TEXT NOT NULL DEFAULT '',
    attempted_at   TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_login_history_user ON login_history(user_id, attempted_at);
CREATE INDEX idx_login_history_username ON login_history(username, attempted_at);

CREATE TABLE federation_members (
    home_id    TEXT NOT NULL,
    id         TEXT NOT NULL,
    enabled    BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (home_id, id)
);

CREATE TABLE federation_audit_events (
    id         TEXT PRIMARY KEY,
    home_id    TEXT NOT NULL,
    type       TEXT NOT NULL,
    member_id  TEXT NOT NULL DEFAULT '',
    project_id TEXT NOT NULL DEFAULT '',
    actor_id   TEXT NOT NULL DEFAULT '',
    detail     TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_federation_audit_home_created ON federation_audit_events(home_id, created_at DESC);
