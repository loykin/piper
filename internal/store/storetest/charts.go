// Package storetest has checks of whole databases that SQLite and PostgreSQL share.
package storetest

import (
	"slices"
	"testing"

	"github.com/loykin/piper/internal/experimentchart"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
)

// ExperimentPageMigration puts charts into the empty database cfg names as they
// were before y became a list and the page a document, and metrics of a run that
// is gone, and migrates it again.
func ExperimentPageMigration(t *testing.T, cfg store.DBConfig) {
	t.Helper()
	repos, err := execstore.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range append(slices.Clone(beforeDeployments),
		// Undoes 00009.
		`ALTER TABLE experiment_charts RENAME COLUMN page_json TO charts_json`,
		`INSERT INTO projects (id, created_at) VALUES ('old', CURRENT_TIMESTAMP)`,
		`INSERT INTO experiment_charts (project_id, experiment, charts_json, revision, updated_at) VALUES
			('old', 'two', '[{"id":"b","type":"bars","title":"it''s 한글","y":"metric:fit/loss"},{"id":"a","type":"scatter","y":"metric:fit/acc","x":"param:fit/lr"}]', 'r', CURRENT_TIMESTAMP),
			('old', 'none', '[]', 'r', CURRENT_TIMESTAMP)`,
		`INSERT INTO runs (id, project_id, pipeline_name, status, started_at, pipeline_yaml) VALUES ('r', 'old', 'p', 'success', CURRENT_TIMESTAMP, '')`,
		`INSERT INTO run_metrics (project_id, run_id, step_name, key, value, recorded_at) VALUES
			('old', 'r', 's', 'loss', 1, CURRENT_TIMESTAMP), ('old', 'gone', 's', 'loss', 1, CURRENT_TIMESTAMP)`,
		// Undoes 00008, which runs again after 00007.
		`ALTER TABLE pipeline_templates DROP COLUMN created_by`,
		`ALTER TABLE pipeline_templates DROP COLUMN client_id`,
		// Undoes 00013, 00012 and 00011.
		`DROP TABLE project_retention`,
		`ALTER TABLE runs DROP COLUMN keep`,
		`DROP INDEX idx_runs_deleting`,
		`ALTER TABLE runs DROP COLUMN deletion`,
		`ALTER TABLE runs DROP COLUMN files_deleted_at`,
		// Undoes 00010.
		`DROP INDEX idx_runs_experiment`,
		`DELETE FROM goose_execution_version WHERE version_id >= 7`,
	) {
		if _, err := repos.DB().Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := repos.Close(); err != nil {
		t.Fatal(err)
	}
	if repos, err = execstore.Open(cfg); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = repos.Close() }()
	var metricsOf []string
	if err := repos.SQLX().Select(&metricsOf, `SELECT run_id FROM run_metrics`); err != nil || !slices.Equal(metricsOf, []string{"r"}) {
		t.Errorf("runs with metrics = %v, %v; those of deleted runs go", metricsOf, err)
	}
	charts := experimentchart.NewService(repos.ExperimentChart)
	two, err := charts.Get(t.Context(), "old", "two")
	if err != nil || len(two.Charts) != 2 {
		t.Fatalf("charts = %+v, %v", two, err)
	}
	if b, a := two.Charts[0], two.Charts[1]; b.ID != "b" || b.Title != "it's 한글" || !slices.Equal(b.Y, []string{"metric:fit/loss"}) ||
		a.ID != "a" || a.X != "param:fit/lr" || !slices.Equal(a.Y, []string{"metric:fit/acc"}) || two.Revision != "r" {
		t.Errorf("charts = %+v", two)
	}
	if none, err := charts.Get(t.Context(), "old", "none"); err != nil || none == nil || none.Charts == nil || len(none.Charts) != 0 {
		t.Errorf("no charts = %+v, %v", none, err)
	}
}
