package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"github.com/loykin/dbstore"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"
	_ "modernc.org/sqlite"

	"github.com/loykin/piper/internal/logstore"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/internal/store/postgres"
	"github.com/loykin/piper/internal/store/sqlite"
	"github.com/loykin/piper/pkg/alerting"
	"github.com/loykin/piper/pkg/credential"
	"github.com/loykin/piper/pkg/federation"
	"github.com/loykin/piper/pkg/integration/mlflow"
	"github.com/loykin/piper/pkg/integration/outbox"
	"github.com/loykin/piper/pkg/notebook"
	"github.com/loykin/piper/pkg/notebook/execution"
	"github.com/loykin/piper/pkg/pipeline/run"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/schedule"
	"github.com/loykin/piper/pkg/serving"
	"github.com/loykin/piper/pkg/template"
	"github.com/loykin/piper/pkg/upload"
	"github.com/loykin/piper/pkg/viewer"
)

// DBConfig selects one plane's database. Driver is "sqlite" (default) or
// "postgres"; Path is the SQLite file and DSN the Postgres connection string.
// The two planes' Postgres DSNs may name the same database: their table sets
// are disjoint and each migration set has its own version table.
type DBConfig struct {
	Driver string
	Path   string
	DSN    string
}

// conn is one plane's open database: the pool and its executor.
type conn struct {
	// db is owned by adapter; retained for DB() and rebinding queries.
	// Callers must not use DB() after Close.
	db       *sqlx.DB
	adapter  *sqlxadapter.Adapter
	executor *dbstore.Executor[*sqlx.DB]
	driver   string
}

// ControlRepos holds the control plane's repositories (users, sessions and
// memberships are built by the auth factory over Executor). Only the control
// plane receives it (docs/design/control-execution-split.md §2).
type ControlRepos struct {
	Directory  project.Repository
	Federation federation.Repository
	conn
}

// ExecutionRepos holds the execution plane's repositories. Only the
// execution plane receives it.
type ExecutionRepos struct {
	Project           project.ExecutionRepository
	Run               run.Repository
	Submission        run.SubmissionRepository
	ProjectMutation   projectclient.MutationRepository
	Step              run.StepRepository
	Schedule          schedule.Repository
	AlertRule         alerting.Repository
	Credential        credential.Repository
	Viewer            viewer.Repository
	Serving           serving.Repository
	Notebook          notebook.Repository
	NotebookVolume    notebook.VolumeRepository
	NotebookExecution execution.Repository
	PipelineTemplate  template.Repository
	Upload            upload.Repository
	Mlflow            mlflow.Repository
	Outbox            outbox.Repository
	// Stats is the built-in database backend for logs and metrics
	// (pkg/statsstore). The App opens the statsstore.Store over it.
	Stats *logstore.DB
	conn
}

// OpenControl opens and migrates the control plane's database.
func OpenControl(cfg DBConfig) (*ControlRepos, error) {
	c, err := openPlane(cfg, PlaneControl)
	if err != nil {
		return nil, err
	}
	if c.driver == "postgres" {
		return &ControlRepos{
			Directory:  postgres.NewDirectoryRepo(c.executor, PrimarySource),
			Federation: postgres.NewFederationRepo(c.executor, PrimarySource),
			conn:       c,
		}, nil
	}
	return &ControlRepos{
		Directory:  sqlite.NewDirectoryRepo(c.executor, PrimarySource),
		Federation: sqlite.NewFederationRepo(c.executor, PrimarySource),
		conn:       c,
	}, nil
}

// OpenExecution opens and migrates the execution plane's database.
func OpenExecution(cfg DBConfig) (*ExecutionRepos, error) {
	c, err := openPlane(cfg, PlaneExecution)
	if err != nil {
		return nil, err
	}
	exec := c.executor
	if c.driver == "postgres" {
		return &ExecutionRepos{
			Project:           postgres.NewProjectRepo(exec, PrimarySource),
			Run:               postgres.NewRunRepo(exec, PrimarySource),
			Submission:        postgres.NewSubmissionRepo(exec, PrimarySource),
			ProjectMutation:   postgres.NewProjectMutationRepo(exec, PrimarySource),
			Step:              postgres.NewStepRepo(exec, PrimarySource),
			Schedule:          postgres.NewScheduleRepo(exec, PrimarySource),
			AlertRule:         postgres.NewAlertRuleRepo(exec, PrimarySource),
			Credential:        postgres.NewCredentialRepo(exec, PrimarySource),
			Serving:           postgres.NewServingRepo(exec, PrimarySource),
			Notebook:          postgres.NewNotebookRepo(exec, PrimarySource),
			NotebookVolume:    postgres.NewNotebookVolumeRepo(exec, PrimarySource),
			NotebookExecution: postgres.NewNotebookExecutionRepo(exec, PrimarySource),
			PipelineTemplate:  postgres.NewPipelineRepo(exec, PrimarySource),
			Upload:            postgres.NewUploadRepo(exec, PrimarySource),
			Mlflow:            postgres.NewMlflowRepo(exec, PrimarySource, mlflow.DefaultSSRFPolicy()),
			Outbox:            postgres.NewOutboxRepo(exec, PrimarySource),
			Viewer:            postgres.NewViewerRepo(exec, PrimarySource),
			Stats:             logstore.New(exec, PrimarySource),
			conn:              c,
		}, nil
	}
	return &ExecutionRepos{
		Project:           sqlite.NewProjectRepo(exec, PrimarySource),
		Run:               sqlite.NewRunRepo(exec, PrimarySource),
		Submission:        sqlite.NewSubmissionRepo(exec, PrimarySource),
		ProjectMutation:   sqlite.NewProjectMutationRepo(exec, PrimarySource),
		Step:              sqlite.NewStepRepo(exec, PrimarySource),
		Schedule:          sqlite.NewScheduleRepo(exec, PrimarySource),
		AlertRule:         sqlite.NewAlertRuleRepo(exec, PrimarySource),
		Credential:        sqlite.NewCredentialRepo(exec, PrimarySource),
		Serving:           sqlite.NewServingRepo(exec, PrimarySource),
		Notebook:          sqlite.NewNotebookRepo(exec, PrimarySource),
		NotebookVolume:    sqlite.NewNotebookVolumeRepo(exec, PrimarySource),
		NotebookExecution: sqlite.NewNotebookExecutionRepo(exec, PrimarySource),
		PipelineTemplate:  sqlite.NewPipelineRepo(exec, PrimarySource),
		Upload:            sqlite.NewUploadRepo(exec, PrimarySource),
		Mlflow:            sqlite.NewMlflowRepo(exec, PrimarySource, mlflow.DefaultSSRFPolicy()),
		Outbox:            sqlite.NewOutboxRepo(exec, PrimarySource),
		Viewer:            sqlite.NewViewerRepo(exec, PrimarySource),
		Stats:             logstore.New(exec, PrimarySource),
		conn:              c,
	}, nil
}

// openPlane opens cfg's database and runs the plane's migrations.
func openPlane(cfg DBConfig, plane Plane) (conn, error) {
	driver := normalizeDriver(cfg.Driver)
	var dsn string
	var pool dbstore.PoolConfig
	switch driver {
	case "sqlite":
		if cfg.Path == "" {
			return conn{}, fmt.Errorf("%s database: sqlite path is required", plane)
		}
		dsn, pool = cfg.Path+"?_journal=WAL&_timeout=5000&_foreign_keys=on", sqlitePoolConfig()
	case "postgres":
		if cfg.DSN == "" {
			return conn{}, fmt.Errorf("%s database: postgres dsn is required", plane)
		}
		dsn, pool = cfg.DSN, postgresPoolConfig()
	default:
		return conn{}, fmt.Errorf("%s database: unsupported db driver: %s", plane, cfg.Driver)
	}
	db, adapter, executor, err := openDBStore(driver, dsn, pool)
	if err != nil {
		return conn{}, fmt.Errorf("open %s database (%s): %w", plane, driver, err)
	}
	if err := Migrate(context.Background(), db, driver, plane); err != nil {
		adapter.Close()
		return conn{}, err
	}
	return conn{db: db, adapter: adapter, executor: executor, driver: driver}, nil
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
func (r conn) Close() error {
	if r.adapter != nil {
		r.adapter.Close()
		return nil
	}
	return nil
}

// DB returns the underlying *sql.DB (the auth factory builds its repositories
// over the control plane's). Must not be used after Close.
func (r conn) DB() *sql.DB {
	if r.db == nil {
		return nil
	}
	return r.db.DB
}

// Executor returns the dbstore Executor for constructing additional repositories
// (e.g. auth repos) that share the same pool and throttle policy.
func (r conn) Executor() *dbstore.Executor[*sqlx.DB] {
	return r.executor
}

// Driver returns the normalized database driver: "sqlite" or "postgres".
func (r conn) Driver() string { return r.driver }

// DeleteRun removes a run and all its steps atomically. Logs and metrics have
// their own retention lifecycle and deliberately survive run deletion.
func (r *ExecutionRepos) DeleteRun(ctx context.Context, projectID, id string) error {
	return sqlxadapter.RunTx(r.executor, ctx, PrimarySource, func(ctx context.Context, tx *sqlx.Tx) error {
		for _, q := range deleteRunQueries(r.db) {
			if _, err := tx.ExecContext(ctx, q, projectID, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeleteRuns removes multiple runs and their steps atomically. Stats survive.
func (r *ExecutionRepos) DeleteRuns(ctx context.Context, projectID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return sqlxadapter.RunTx(r.executor, ctx, PrimarySource, func(ctx context.Context, tx *sqlx.Tx) error {
		for _, spec := range deleteRunsQueries() {
			query, args, err := sqlx.In(spec.query, projectID, ids)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, r.db.Rebind(query), args...); err != nil {
				return err
			}
		}
		return nil
	})
}

func deleteRunQueries(db *sqlx.DB) []string {
	return []string{
		db.Rebind(`DELETE FROM steps WHERE project_id=? AND run_id=?`),
		db.Rebind(`DELETE FROM runs WHERE project_id=? AND id=?`),
	}
}

func deleteRunsQueries() []struct {
	query string
} {
	return []struct {
		query string
	}{
		{`DELETE FROM steps WHERE project_id=? AND run_id IN (?)`},
		{`DELETE FROM runs WHERE project_id=? AND id IN (?)`},
	}
}
