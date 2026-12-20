package postgres

import "github.com/loykin/piper/internal/history"

// historyWhere is the WHERE clause of a history list or count: the
// project's rows whose name contains f.Name.
func historyWhere(projectID string, f history.Filter) (string, []any) {
	where := "project_id=?"
	args := []any{projectID}
	if f.Name != "" {
		where += " AND name ILIKE ?"
		args = append(args, "%"+f.Name+"%")
	}
	return where, args
}
