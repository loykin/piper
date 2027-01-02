package storetest

import (
	"slices"
	"testing"

	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
)

// beforeDeployments undoes 00015.
var beforeDeployments = []string{
	`DROP VIEW services`,
	`DROP TABLE service_deployments`,
	`CREATE TABLE services (project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE, name TEXT NOT NULL,
		run_id TEXT NOT NULL DEFAULT '', artifact TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'stopped', endpoint TEXT NOT NULL DEFAULT '',
		yaml TEXT NOT NULL DEFAULT '', created_at TIMESTAMPTZ NOT NULL, updated_at TIMESTAMPTZ NOT NULL, namespace TEXT NOT NULL DEFAULT '',
		created_by TEXT NOT NULL DEFAULT '', reason TEXT NOT NULL DEFAULT '', PRIMARY KEY (project_id, name))`,
}

// ServiceMigration puts services into the empty database cfg names as they were
// before they had deployments, and migrates it. Each is the one deployment of its
// name, without an id, as what runs of it has none.
func ServiceMigration(t *testing.T, cfg store.DBConfig) {
	t.Helper()
	repos, err := execstore.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range append(slices.Clone(beforeDeployments),
		`INSERT INTO projects (id, created_at) VALUES ('old', CURRENT_TIMESTAMP)`,
		`INSERT INTO services (project_id, name, run_id, artifact, status, endpoint, yaml, created_at, updated_at, namespace, created_by, reason) VALUES
			('old', 'up', 'r', 's/m', 'running', 'http://up', 'kind: ModelService', '2027-01-01 10:00:00+00:00', '2027-01-01 11:00:00+00:00', 'ns', 'dana', ''),
			('old', 'down', '', 'upload:m', 'failed', '', 'x', '2027-01-01 10:00:00+00:00', '2027-01-01 11:00:00+00:00', '', '', 'exit 1')`,
		`DELETE FROM goose_execution_version WHERE version_id >= 15`,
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
	up, err := repos.Serving.Get(t.Context(), "old", "up")
	if err != nil || up == nil || up.ID != "" || up.RunID != "r" || up.Artifact != "s/m" || up.Status != serving.StatusRunning || up.Endpoint != "http://up" ||
		up.YAML != "kind: ModelService" || up.Namespace != "ns" || up.CreatedBy != "dana" || up.UpdatedAt.Sub(up.CreatedAt).Hours() != 1 {
		t.Fatalf("service = %+v, %v", up, err)
	}
	if down, err := repos.Serving.Get(t.Context(), "old", "down"); err != nil || down.Status != serving.StatusFailed || down.Reason != "exit 1" {
		t.Fatalf("service = %+v, %v", down, err)
	}
	// Its next deployment replaces it.
	older, err := repos.Serving.Add(t.Context(), &serving.Service{ProjectID: "old", Name: "up", ID: "new", Status: serving.StatusStarting})
	if err != nil || len(older) != 1 || older[0].ID != "" {
		t.Fatalf("older = %+v, %v", older, err)
	}
	if err := repos.Serving.End(t.Context(), up, "replaced"); err != nil {
		t.Fatal(err)
	}
	if now, err := repos.Serving.Get(t.Context(), "old", "up"); err != nil || now.ID != "new" {
		t.Fatalf("service = %+v, %v", now, err)
	}
}
