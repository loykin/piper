// Package store opens one plane's database and runs that plane's
// migrations. It is plane-neutral: the control plane's repositories are in
// controlstore and the execution plane's in execstore, so neither plane
// depends on the other's domain packages
// (docs/design/control-execution-split.md §1, §2).
package store

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"github.com/loykin/dbstore"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"
	_ "modernc.org/sqlite"
)

// DBConfig selects one plane's database. Driver is "sqlite" (default) or
// "postgres"; Path is the SQLite file and DSN the Postgres connection string.
// The two planes' Postgres DSNs may name the same database: their table sets
// are disjoint and each migration set has its own version table.
//
// It is the database block of each plane's configuration (server.db.control,
// server.db.execution); an empty SQLite Path means the plane's default file
// under the data directory, which the plane fills in before Open.
type DBConfig struct {
	Driver string `yaml:"driver" mapstructure:"driver"`
	Path   string `yaml:"path" mapstructure:"path"`
	DSN    string `yaml:"dsn" mapstructure:"dsn"`
}

// Conn is one plane's open database: the pool and its executor. Each
// plane's store (controlstore, execstore) embeds it.
type Conn struct {
	// db is owned by adapter; retained for DB() and rebinding queries.
	// Callers must not use DB() after Close.
	db       *sqlx.DB
	adapter  *sqlxadapter.Adapter
	executor *dbstore.Executor[*sqlx.DB]
	driver   string
	// keepsSpace is why a SQLite file cannot shrink; nil when it can.
	keepsSpace error
}

// Open opens cfg's database and runs plane's migrations.
func Open(cfg DBConfig, plane Plane) (Conn, error) { return openPlane(cfg, plane) }

// openPlane opens cfg's database and runs the plane's migrations.
func openPlane(cfg DBConfig, plane Plane) (Conn, error) {
	driver := normalizeDriver(cfg.Driver)
	var dsn string
	var pool dbstore.PoolConfig
	switch driver {
	case "sqlite":
		if cfg.Path == "" {
			return Conn{}, fmt.Errorf("%s database: sqlite path is required", plane)
		}
		// Times are stored as text and compared as text, so every one is
		// written in UTC, whatever zone the caller's value has.
		dsn, pool = cfg.Path+"?_journal=WAL&_timeout=5000&_foreign_keys=on&_timezone=UTC", sqlitePoolConfig()
	case "postgres":
		if cfg.DSN == "" {
			return Conn{}, fmt.Errorf("%s database: postgres dsn is required", plane)
		}
		dsn, pool = cfg.DSN, postgresPoolConfig()
	default:
		return Conn{}, fmt.Errorf("%s database: unsupported db driver: %s", plane, cfg.Driver)
	}
	db, adapter, executor, err := openDBStore(driver, dsn, pool)
	if err != nil {
		return Conn{}, fmt.Errorf("open %s database (%s): %w", plane, driver, err)
	}
	if err := Migrate(context.Background(), db, driver, plane); err != nil {
		adapter.Close()
		return Conn{}, err
	}
	conn := Conn{db: db, adapter: adapter, executor: executor, driver: driver}
	if driver == "sqlite" {
		if conn.keepsSpace = returnsSpace(context.Background(), db, plane); conn.keepsSpace != nil {
			slog.Warn("the database file will not shrink when data is deleted", "plane", plane, "err", conn.keepsSpace)
		}
	}
	return conn, nil
}

// normalizeDriver maps the accepted driver spellings to "sqlite" or
// "postgres"; anything else is returned unchanged (and rejected).
func normalizeDriver(driver string) string {
	switch driver {
	case "", "sqlite", "sqlite3":
		return "sqlite"
	case "postgres", "postgresql":
		return "postgres"
	default:
		return driver
	}
}

// PrimarySource is the datasource name registered in the pool.
const PrimarySource = "primary"

type driverAdapter struct {
	driver string
	db     *sqlx.DB
	apply  func(*sqlx.DB, dbstore.PoolConfig)
}

func (d *driverAdapter) Open(cfg dbstore.SourceConfig) (*sqlx.DB, error) {
	db, err := sqlx.Connect(d.driver, cfg.DSN)
	if err != nil {
		return nil, err
	}
	d.db = db
	return db, nil
}

func (d *driverAdapter) ApplyPoolConfig(db *sqlx.DB, cfg dbstore.PoolConfig) {
	d.apply(db, cfg)
}

func openDBStore(driver, dsn string, cfg dbstore.PoolConfig) (*sqlx.DB, *sqlxadapter.Adapter, *dbstore.Executor[*sqlx.DB], error) {
	adapter := &driverAdapter{driver: driver, apply: sqlxadapter.ApplyPoolConfig}
	if driver == "sqlite" {
		adapter.apply = applySQLitePoolConfig
	}

	sa := sqlxadapter.New()
	sa.RegisterDriver(driver, adapter)
	if err := sa.Open(PrimarySource, dbstore.SourceConfig{
		Driver:     driver,
		DSN:        dsn,
		PoolConfig: cfg,
	}); err != nil {
		return nil, nil, nil, err
	}
	return adapter.db, sa, sa.Executor(), nil
}

func sqlitePoolConfig() dbstore.PoolConfig {
	return dbstore.PoolConfig{
		MaxOpenConns:   1,
		MaxIdleConns:   1,
		MaxLifetime:    0,
		MaxIdleTime:    5 * time.Minute,
		MaxConcurrency: 1,
	}
}

func postgresPoolConfig() dbstore.PoolConfig {
	return dbstore.PoolConfig{
		MaxOpenConns:   25,
		MaxIdleConns:   5,
		MaxLifetime:    5 * time.Minute,
		MaxIdleTime:    5 * time.Minute,
		MaxConcurrency: 25,
	}
}

func applySQLitePoolConfig(db *sqlx.DB, cfg dbstore.PoolConfig) {
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxIdleTime(cfg.MaxIdleTime)
	db.SetConnMaxLifetime(cfg.MaxLifetime)
}

// Close closes the underlying pool.
func (r Conn) Close() error {
	if r.adapter != nil {
		r.adapter.Close()
		return nil
	}
	return nil
}

// DB returns the underlying *sql.DB (the auth factory builds its repositories
// over the control plane's). Must not be used after Close.
func (r Conn) DB() *sql.DB {
	if r.db == nil {
		return nil
	}
	return r.db.DB
}

// Executor returns the dbstore Executor for constructing additional repositories
// (e.g. auth repos) that share the same pool and throttle policy.
func (r Conn) Executor() *dbstore.Executor[*sqlx.DB] {
	return r.executor
}

// SQLX returns the pool for building queries (Rebind) in a plane's store.
func (r Conn) SQLX() *sqlx.DB { return r.db }

// Driver returns the normalized database driver: "sqlite" or "postgres".
func (r Conn) Driver() string { return r.driver }
