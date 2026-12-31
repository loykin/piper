package storetest

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/controlstore"
	"github.com/loykin/piper/internal/store/execstore"
)

type row struct {
	id   string
	age  int // days
	more string
	stay bool
}

// Records checks that the records of both planes go when their story ended before
// the period, and that what is still in use stays, however old.
func Records(t *testing.T, repos *execstore.Repos, control *controlstore.Repos) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	exec := func(conn store.Conn, query string, args ...any) {
		t.Helper()
		if _, err := conn.DB().ExecContext(ctx, conn.SQLX().Rebind(query), args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	project(t, repos, "rec")
	exec(repos.Conn, `INSERT INTO runs (id, project_id, pipeline_name, status, started_at, pipeline_yaml) VALUES ('live', 'rec', 'p', 'running', ?, '')`, now)
	exec(repos.Conn, `INSERT INTO mlflow_integrations (id, project_id, name, tracking_uri, credential_ref) VALUES ('ml', 'rec', 'ml', 'http://x', '')`)

	// Each query takes a time, the id and what more is.
	const (
		notebook  = `INSERT INTO notebook_history (project_id, stopped_at, name, status) VALUES ('rec', ?, ?, ?)`
		service   = `INSERT INTO service_history (project_id, stopped_at, name, status) VALUES ('rec', ?, ?, ?)`
		request   = `INSERT INTO run_requests (project_id, template_version_id, template_name, template_version, runs_json, created_at, updated_at, id, status) VALUES ('rec', 'v', 't', 1, '[]', '2020-01-01 00:00:00', ?, ?, ?)`
		execution = `INSERT INTO notebook_executions (project_id, notebook_name, updated_at, id, status) VALUES ('rec', 'nb', ?, ?, ?)`
		delivered = `INSERT INTO integration_outbox_events (integration_id, project_id, aggregate_type, event_type, payload_json, sequence, created_at, delivered_at, id, status, aggregate_id) VALUES ('ml', 'rec', 'pipeline_run', 'e', '{}', 1, '2020-01-01 00:00:00', ?, ?, 'delivered', ?)`
		later     = `INSERT INTO integration_outbox_events (integration_id, project_id, aggregate_type, event_type, payload_json, sequence, created_at, id, status, aggregate_id) VALUES ('ml', 'rec', 'pipeline_run', 'e', '{}', 2, ?, ?, ?, 'live')`
		login     = `INSERT INTO login_history (attempted_at, id, username) VALUES (?, ?, ?)`
		event     = `INSERT INTO federation_audit_events (created_at, id, home_id, type) VALUES (?, ?, ?, 'x')`
	)
	check := func(conn store.Conn, tables []store.Records, table, id string, inserts map[string][]row) {
		t.Helper()
		var want []string
		for query, rows := range inserts {
			for _, r := range rows {
				exec(conn, query, now.AddDate(0, 0, -r.age), r.id, r.more)
				if r.stay {
					want = append(want, r.id)
				}
			}
		}
		i := slices.IndexFunc(tables, func(r store.Records) bool { return r.Table == table })
		if i < 0 {
			t.Fatalf("%s is no record", table)
		}
		if _, err := conn.RecordJobs(0, tables[i:i+1])[0].Run(ctx, now); err != nil {
			t.Fatal(err)
		}
		deleted, err := conn.RecordJobs(90*24*time.Hour, tables[i:i+1])[0].Run(ctx, now)
		var got []string
		if err == nil {
			err = conn.SQLX().Select(&got, `SELECT `+id+` FROM `+table)
		}
		slices.Sort(got)
		slices.Sort(want)
		if err != nil || !slices.Equal(got, want) || !slices.Contains([]int64{1, 2, 3}, deleted[table]) {
			t.Errorf("%s: %v left of %v, deleted %v, %v", table, got, want, deleted, err)
		}
	}
	history := []row{{"old", 91, "stopped", false}, {"new", 89, "stopped", true}}
	check(repos.Conn, execstore.Records(), "notebook_history", "name", map[string][]row{notebook: history})
	check(repos.Conn, execstore.Records(), "service_history", "name", map[string][]row{service: history})
	check(repos.Conn, execstore.Records(), "run_requests", "id", map[string][]row{request: {
		{"started", 91, "started", false}, {"denied", 91, "denied", false}, {"new", 89, "started", true}, {"waits", 400, "awaiting_approval", true}, {"starting", 400, "starting", true}}})
	check(repos.Conn, execstore.Records(), "notebook_executions", "id", map[string][]row{execution: {
		{"done", 91, "succeeded", false}, {"cancelled", 91, "cancelled", false}, {"new", 89, "failed", true},
		{"waits", 400, "awaiting_approval", true}, {"queued", 400, "queued", true}, {"running", 400, "running", true}, {"cancelling", 400, "cancelling", true}}})
	check(repos.Conn, execstore.Records(), "integration_outbox_events", "id", map[string][]row{
		delivered: {{"gone", 91, "gone", false}, {"first", 91, "live", false}, {"new", 89, "other", true}},
		// The next event of the run counts from this one.
		later: {{"last", 91, "delivered", true}},
	})
	exec(repos.Conn, `UPDATE integration_outbox_events SET status='pending', id='undelivered', aggregate_id='gone' WHERE id='last'`)
	for _, job := range repos.RecordJobs(24*time.Hour, execstore.Records()) {
		if _, err := job.Run(ctx, now.AddDate(1, 0, 0)); err != nil {
			t.Fatal(err)
		}
	}
	var left []string
	if err := repos.SQLX().Select(&left, `SELECT id FROM integration_outbox_events`); err != nil || !slices.Equal(left, []string{"undelivered"}) {
		t.Errorf("events left = %v, %v; want the one not delivered", left, err)
	}

	check(control.Conn, controlstore.Audit(), "login_history", "id", map[string][]row{login: {{"old", 91, "u", false}, {"new", 89, "u", true}}})
	check(control.Conn, controlstore.Audit(), "federation_audit_events", "id", map[string][]row{event: {{"old", 91, "h", false}, {"new", 89, "h", true}}})
}
