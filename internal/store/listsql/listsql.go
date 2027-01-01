// Package listsql reads a listing.Query from a table, the same way for every
// list and both databases. lists.go declares what each list searches and
// sorts by.
package listsql

import (
	"context"
	"strings"

	"github.com/jmoiron/sqlx"

	"github.com/loykin/piper/internal/listing"
)

// List is what a list can be searched and sorted by. Its texts are SQL and
// never come from a request.
type List struct {
	From   string
	Search []string
	// Sort is the column of every sort name; a name is the API's field.
	Sort map[string]string
	// Order is the order without a sort. It must end with Key.
	Order string
	// Key tells rows apart that are equal in the order, so that no row is on
	// two pages or on none.
	Key string
}

// Where is the conditions of a list and their arguments, in order.
type Where struct {
	from  []any // arguments of the list's From
	conds []string
	args  []any
}

// InProject starts the conditions of every list of a project.
func InProject(projectID string) Where { return Where{}.And("project_id=?", projectID) }

// And adds a condition.
func (w Where) And(cond string, args ...any) Where {
	w.conds = append(w.conds[:len(w.conds):len(w.conds)], cond)
	w.args = append(w.args[:len(w.args):len(w.args)], args...)
	return w
}

// Equal adds column=value, unless value is empty: a filter nobody gave.
func (w Where) Equal(column, value string) Where {
	if value == "" {
		return w
	}
	return w.And(column+"=?", value)
}

// In adds column IN values, unless there are none.
func (w Where) In(column string, values []string) Where {
	if len(values) == 0 {
		return w
	}
	args := make([]any, len(values))
	for i, value := range values {
		args[i] = value
	}
	return w.And(column+" IN (?"+strings.Repeat(",?", len(values)-1)+")", args...)
}

func (w Where) sql() string {
	if len(w.conds) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(w.conds, " AND ")
}

var literal = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// Select reads the part of l that q asks for. T is the type of a row.
func Select[T any](ctx context.Context, db *sqlx.DB, l List, columns string, where Where, q listing.Query) (listing.Page[T], error) {
	order := l.Order
	if q.Sort != "" {
		name, descending := strings.CutPrefix(q.Sort, "-")
		column, ok := l.Sort[name]
		if !ok {
			return listing.Page[T]{}, listing.ErrSort
		}
		// Without a word about NULL the databases differ.
		direction := " ASC NULLS FIRST"
		if descending {
			direction = " DESC NULLS LAST"
		}
		order = column + direction
		if column != l.Key {
			order += ", " + l.Key + direction
		}
	}
	if q.Search != "" && len(l.Search) > 0 {
		needle := "%" + literal.Replace(q.Search) + "%"
		conds, args := make([]string, len(l.Search)), make([]any, len(l.Search))
		for i, column := range l.Search {
			conds[i], args[i] = "LOWER("+column+`) LIKE LOWER(?) ESCAPE '\'`, needle
		}
		where = where.And("("+strings.Join(conds, " OR ")+")", args...)
	}
	args := append(append([]any{}, where.from...), where.args...)
	query, pageArgs := "SELECT "+columns+" FROM "+l.From+where.sql()+" ORDER BY "+order, args
	if q.Limit > 0 {
		query += " LIMIT ? OFFSET ?"
		pageArgs = append(args[:len(args):len(args)], q.Limit, q.Offset)
	}
	items := []T{}
	if err := db.SelectContext(ctx, &items, db.Rebind(query), pageArgs...); err != nil {
		return listing.Page[T]{}, err
	}
	page := listing.All(items)
	if q.Limit == 0 || (len(items) < q.Limit && (len(items) > 0 || q.Offset == 0)) {
		page.Total += q.Offset
		return page, nil
	}
	err := db.GetContext(ctx, &page.Total, db.Rebind("SELECT COUNT(*) FROM "+l.From+where.sql()), args...)
	return page, err
}

// Reader is a repository's connection.
type Reader interface {
	Run(ctx context.Context, fn func(context.Context, *sqlx.DB) error) error
}

// Read is Select on a repository's connection.
func Read[T any](ctx context.Context, r Reader, l List, columns string, where Where, q listing.Query) (page listing.Page[T], err error) {
	err = r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		page, err = Select[T](ctx, db, l, columns, where, q)
		return err
	})
	return page, err
}
