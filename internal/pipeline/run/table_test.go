package run

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParseTableReadsAQuotedHeaderAfterAByteOrderMark(t *testing.T) {
	got, err := parseTable(strings.NewReader("\ufeff\"id\",\"loss\"\n1,2\n"), ',')
	if err != nil || got.Columns[0].Name != "id" {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestParseTable(t *testing.T) {
	got, err := parseTable(strings.NewReader("\ufeff,날짜,when,code,\"a\nb\",mixed,none,id,at\n"+
		"0,2026-01-02,2026-01-02 03:04:05.5,007,1.5,1,,123456789012345678,2026-01-02T03:04:05+09:00\n"+
		"1,2026-01-03,2026-01-02 03:05:00,010,nan,x,,1,2026-01-02T03:04:05Z\n"+
		"2,,,,-2e3,,,2,\n"), ',')
	if err != nil {
		t.Fatal(err)
	}
	want := []TableColumn{
		{"column 1", ColumnNumber}, {"날짜", ColumnTime}, {"when", ColumnTime}, {"code", ColumnText}, {"a b", ColumnNumber},
		{"mixed", ColumnText}, {"none", ColumnText}, {"id", ColumnText}, {"at", ColumnText},
	}
	if !reflect.DeepEqual(got.Columns, want) {
		t.Errorf("columns = %+v", got.Columns)
	}
	if row := got.Rows[1]; row[0] != 1.0 || row[1] != "2026-01-03" || row[3] != "010" || row[4] != nil {
		t.Errorf("row = %v", row)
	}
	if row := got.Rows[2]; row[1] != nil || row[4] != -2000.0 {
		t.Errorf("row = %v", row)
	}
}

func TestParseTableRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		content, message string
		err              error
	}{
		"empty":     {"", "empty", ErrNotTable},
		"uneven":    {"a,b\n1,2\n1\n", "line 3", ErrNotTable},
		"twice":     {"a,a\n1,2\n", `"a"`, ErrNotTable},
		"not UTF-8": {"a\n\xb0\xa1\n", "UTF-8", ErrNotTable},
		"columns":   {strings.Repeat("a,", MaxTableColumns) + "b\n", "101 columns", ErrTableTooLarge},
		"rows":      {"a\n" + strings.Repeat("1\n", MaxTableRows+1), "50000 rows", ErrTableTooLarge},
	} {
		if _, err := parseTable(strings.NewReader(tc.content), ','); !errors.Is(err, tc.err) || !strings.Contains(err.Error(), tc.message) {
			t.Errorf("%s: %v", name, err)
		}
	}
	got, err := parseTable(strings.NewReader("a\tb\n1\t2,3\n"), '\t')
	if err != nil || got.Rows[0][1] != "2,3" {
		t.Errorf("TSV = %+v, %v", got, err)
	}
	if got, err := parseTable(strings.NewReader("a,b\n"), ','); err != nil || len(got.Rows) != 0 || got.Rows == nil {
		t.Errorf("only a header = %+v, %v", got, err)
	}
}
