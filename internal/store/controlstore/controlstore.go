// Package controlstore holds the control plane's repositories over the
// control database: the project directory, the federation directory and
// (built by the auth factory over the same executor) users, sessions and
// memberships. Only the control plane opens it
// (docs/design/control-execution-split.md §2).
package controlstore

import (
	"github.com/loykin/piper/internal/federation"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/controlstore/postgres"
	"github.com/loykin/piper/internal/store/controlstore/sqlite"
)

// Repos holds the control plane's repositories. Only the control plane
// receives it.
type Repos struct {
	Directory  project.Repository
	Federation federation.Repository
	store.Conn
}

// Audit is what tells who did what: sign-ins, and changes of the federation.
func Audit() []store.Records {
	return []store.Records{
		{Table: "login_history", At: "attempted_at"},
		{Table: "federation_audit_events", At: "created_at"},
	}
}

// Open opens and migrates the control plane's database.
func Open(cfg store.DBConfig) (*Repos, error) {
	c, err := store.Open(cfg, store.PlaneControl)
	if err != nil {
		return nil, err
	}
	if c.Driver() == "postgres" {
		return &Repos{
			Directory:  postgres.NewDirectoryRepo(c.Executor(), store.PrimarySource),
			Federation: postgres.NewFederationRepo(c.Executor(), store.PrimarySource),
			Conn:       c,
		}, nil
	}
	return &Repos{
		Directory:  sqlite.NewDirectoryRepo(c.Executor(), store.PrimarySource),
		Federation: sqlite.NewFederationRepo(c.Executor(), store.PrimarySource),
		Conn:       c,
	}, nil
}
