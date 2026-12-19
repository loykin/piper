// Package pgtest gives integration tests a disposable PostgreSQL server.
//
// A test binary starts one server (Start, usually in TestMain) and each test
// takes its own empty database on it (NewDatabase). Starting a container per
// test multiplies the container-startup work of a run by the number of tests,
// and each start is a chance to miss its readiness budget when the Docker host
// is busy; a database per test keeps the isolation without that.
package pgtest

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"sync/atomic"
	"testing"

	_ "github.com/lib/pq"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

// Image is the PostgreSQL image the integration tests run against.
const Image = "postgres:16-alpine"

// Server is one disposable PostgreSQL container.
type Server struct {
	ctr   *tcpostgres.PostgresContainer
	admin *sql.DB
	dsn   string
	next  atomic.Int64
}

// Start starts a PostgreSQL container and waits until it accepts
// connections on its published port: the server's second "ready" log line
// (the image restarts after initdb) and then the port answering on the
// host, which Docker Desktop serves through a proxy that may lag the log.
func Start(ctx context.Context) (*Server, error) {
	ctr, err := tcpostgres.Run(ctx, Image,
		tcpostgres.WithDatabase("postgres_admin"),
		tcpostgres.WithUsername("piper"),
		tcpostgres.WithPassword("piper"),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		if ctr != nil {
			_ = ctr.Terminate(ctx)
		}
		return nil, fmt.Errorf("start postgres container: %w", err)
	}
	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		_ = ctr.Terminate(ctx)
		return nil, fmt.Errorf("postgres connection string: %w", err)
	}
	admin, err := sql.Open("postgres", dsn)
	if err == nil {
		err = admin.PingContext(ctx)
	}
	if err != nil {
		_ = ctr.Terminate(ctx)
		return nil, fmt.Errorf("connect to postgres: %w", err)
	}
	return &Server{ctr: ctr, admin: admin, dsn: dsn}, nil
}

// Close stops the server.
func (s *Server) Close(ctx context.Context) error {
	_ = s.admin.Close()
	return s.ctr.Terminate(ctx)
}

// NewDatabase creates an empty database for the calling test and returns
// its DSN. The database lives until the server stops.
func (s *Server) NewDatabase(t testing.TB) string {
	t.Helper()
	name := fmt.Sprintf("test_%d", s.next.Add(1))
	if _, err := s.admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatalf("create database %s: %v", name, err)
	}
	u, err := url.Parse(s.dsn)
	if err != nil {
		t.Fatalf("parse postgres DSN: %v", err)
	}
	u.Path = "/" + name
	return u.String()
}
