package store_test

import (
	"testing"

	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
)

// export_notebook_executions was a setting nothing read (notebook execution
// export is not implemented); the migration drops it from the schema.
func TestMlflowIntegrationsHasNoNotebookExportColumn(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })

	rows, err := repos.DB().Query(`SELECT name FROM pragma_table_info('mlflow_integrations')`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	seen := 0
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		seen++
		if name == "export_notebook_executions" {
			t.Fatal("mlflow_integrations still has export_notebook_executions")
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if seen == 0 {
		t.Fatal("mlflow_integrations table not found")
	}
}
