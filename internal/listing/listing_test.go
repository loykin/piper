package listing

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestSlice(t *testing.T) {
	items := []string{"b", "Ab", "c", "a"}
	by := map[string]func(a, b string) int{"name": strings.Compare}
	text := func(s string) string { return s }
	for name, tc := range map[string]struct {
		q     Query
		want  []string
		total int
	}{
		"whole":        {Query{}, items, 4},
		"page":         {Query{Limit: 2, Offset: 1}, []string{"Ab", "c"}, 4},
		"past the end": {Query{Limit: 2, Offset: 9}, []string{}, 4},
		"search":       {Query{Search: "B", Limit: 1}, []string{"b"}, 2},
		"descending":   {Query{Sort: "-name", Limit: 2}, []string{"c", "b"}, 4},
	} {
		got, err := Slice(items, tc.q, text, by)
		if err != nil || !slices.Equal(got.Items, tc.want) || got.Total != tc.total || got.Items == nil {
			t.Errorf("%s: %v, %v; want %v of %d", name, got, err, tc.want, tc.total)
		}
	}
	if _, err := Slice(items, Query{Sort: "size"}, text, by); !errors.Is(err, ErrSort) {
		t.Errorf("unknown sort: %v", err)
	}
	if !slices.Equal(items, []string{"b", "Ab", "c", "a"}) {
		t.Errorf("the items were changed: %v", items)
	}
}
