// Package listing is what every list takes and answers, whatever it is read
// from: a page, a search and an order.
package listing

import (
	"cmp"
	"errors"
	"slices"
	"strings"
)

const (
	// DefaultLimit is the page of a request that names none.
	DefaultLimit = 50
	MaxLimit     = 200
)

// ErrSort is the answer to a Sort the list does not have.
var ErrSort = errors.New("this list cannot be sorted by that")

// Query is a part of a list. The zero Query is the whole list, in its own
// order: the server reads that where it needs every row, and only the edges
// (HTTP, MCP) set a limit for the callers that gave none.
type Query struct {
	Limit  int // 0 is no limit
	Offset int // only with a Limit
	// Search is a text one of the list's searched fields contains, in any case.
	Search string
	// Sort is one of the list's sort names, with a leading - for descending.
	Sort string
}

// Page is the rows of a Query, never nil, and how many match it without its
// limit and offset.
type Page[T any] struct {
	Items []T
	Total int
}

// All is a page with every one of items.
func All[T any](items []T) Page[T] {
	if items == nil {
		items = []T{}
	}
	return Page[T]{Items: items, Total: len(items)}
}

// Map is page with every item converted.
func Map[T, R any](page Page[T], convert func(T) R) Page[R] {
	out := Page[R]{Items: make([]R, len(page.Items)), Total: page.Total}
	for i, item := range page.Items {
		out.Items[i] = convert(item)
	}
	return out
}

// Slice applies q to items that are in memory, in their own order. text is
// what Search looks in; by is the list's sort names with the order of each.
func Slice[T any](items []T, q Query, text func(T) string, by map[string]func(a, b T) int) (Page[T], error) {
	if q.Search != "" {
		needle := strings.ToLower(q.Search)
		items = slices.DeleteFunc(slices.Clone(items), func(item T) bool {
			return !strings.Contains(strings.ToLower(text(item)), needle)
		})
	}
	if q.Sort != "" {
		name, descending := strings.CutPrefix(q.Sort, "-")
		order, ok := by[name]
		if !ok {
			return Page[T]{}, ErrSort
		}
		items = slices.Clone(items)
		slices.SortStableFunc(items, func(a, b T) int {
			c := cmp.Or(order(a, b), strings.Compare(text(a), text(b)))
			if descending {
				return -c
			}
			return c
		})
	}
	page := All(items)
	if q.Limit > 0 {
		page.Items = page.Items[min(q.Offset, len(items)):min(q.Offset+q.Limit, len(items))]
	}
	return page, nil
}
