package execstore

import (
	"testing"

	"github.com/loykin/piper/internal/store"
)

// A table that names a run says in runTables what it is to it. Without this the
// metrics of deleted runs were forgotten.
func TestEveryTableOfARunIsKnown(t *testing.T) {
	repos, err := Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	var columns []struct {
		Table  string `db:"t"`
		Column string `db:"c"`
	}
	if err := repos.SQLX().Select(&columns, `SELECT m.name AS t, c.name AS c FROM sqlite_master m, pragma_table_info(m.name) c
		WHERE m.type='table' AND c.name IN ('run_id', 'source_id', 'aggregate_id')`); err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, c := range columns {
		found[c.Table] = true
		if runTables[c.Table].column != c.Column {
			t.Errorf("%s.%s names a run and is not in runTables", c.Table, c.Column)
		}
	}
	for table := range runTables {
		if !found[table] {
			t.Errorf("%s in runTables is no table that names a run", table)
		}
	}
}
