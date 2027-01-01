package statsstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// externalBackend is a store outside of Piper's database. check tells at the
// start why the store cannot be used, as what is wrong then stays wrong, while
// metrics wait for it in the spool. It writes nothing.
type externalBackend interface {
	MetricBackend
	check(ctx context.Context) error
}

// usable reads what no run has, in the way runs are read.
func usable(ctx context.Context, b MetricBackend) error {
	if _, err := b.QueryMetrics(ctx, MetricQuery{ProjectID: "check", RunID: "check", StepName: "check", Keys: []string{"check"}, Limit: 1}); err != nil {
		return fmt.Errorf("metrics cannot be read: %w", err)
	}
	return nil
}

func (b *clickhouseBackend) check(ctx context.Context) error {
	table := b.database + "." + b.metricsTable
	query := fmt.Sprintf("SELECT name, type FROM system.columns WHERE database=%s AND table=%s FORMAT JSON", chQuote(b.database), chQuote(b.metricsTable))
	data, err := b.http.request(ctx, http.MethodPost, "", url.Values{"query": {query}}, nil, "text/plain")
	if err != nil {
		return err
	}
	var columns struct {
		Data []struct{ Name, Type string } `json:"data"`
	}
	if err = json.Unmarshal(data, &columns); err != nil {
		return err
	}
	if len(columns.Data) == 0 {
		return fmt.Errorf("there is no table %s that this login may read", table)
	}
	types := map[string]string{}
	for _, c := range columns.Data {
		types[c.Name] = strings.TrimSuffix(strings.TrimPrefix(c.Type, "LowCardinality("), ")")
	}
	for _, want := range [][2]string{{"id", "Int64"}, {"event_id", "String"}, {"project_id", "String"}, {"run_id", "String"}, {"step_name", "String"}, {"key", "String"}, {"value", "Float64"}, {"ts", "DateTime64"}} {
		if got := types[want[0]]; got != want[1] && !(want[0] == "ts" && strings.HasPrefix(got, want[1])) {
			return fmt.Errorf("column %s of %s has to be %s, not %q", want[0], table, want[1], got)
		}
	}
	if err = b.AppendMetrics(ctx, nil); err != nil {
		return fmt.Errorf("metrics cannot be written: %w", err)
	}
	return usable(ctx, b)
}

func (b *elasticsearchBackend) check(ctx context.Context) error {
	data, err := b.http.request(ctx, http.MethodGet, b.readIndex(), nil, nil, "")
	var status *statusError
	if errors.As(err, &status) && status.code == http.StatusNotFound {
		return fmt.Errorf("there is no index or alias %s", b.metricsIndex)
	}
	if err != nil {
		return err
	}
	var indexes map[string]struct {
		Aliases map[string]struct {
			Write *bool `json:"is_write_index"`
		} `json:"aliases"`
		Mappings struct {
			Properties map[string]struct {
				Type string `json:"type"`
			} `json:"properties"`
		} `json:"mappings"`
	}
	if err = json.Unmarshal(data, &indexes); err != nil {
		return err
	}
	writes := b.weekly
	for name, index := range indexes {
		for _, want := range [][2]string{{"id", "long"}, {"event_id", "keyword"}, {"project_id", "keyword"}, {"run_id", "keyword"}, {"step_name", "keyword"}, {"key", "keyword"}, {"value", "double"}, {"ts", "date"}} {
			if got := index.Mappings.Properties[want[0]].Type; got != want[1] {
				return fmt.Errorf("field %s of the index %s has to be of the type %s, not %q", want[0], name, want[1], got)
			}
		}
		alias, aliased := index.Aliases[b.metricsIndex]
		switch {
		case name == b.metricsIndex, aliased && alias.Write != nil && *alias.Write, aliased && alias.Write == nil && len(indexes) == 1:
			writes = true
		}
	}
	if !writes {
		return fmt.Errorf("%s is no index, and no alias with an index to write to", b.metricsIndex)
	}
	return usable(ctx, b)
}

func (b *influxBackend) check(ctx context.Context) error {
	// A line that is a comment asks for the right to write and writes nothing.
	_, err := b.http.request(ctx, http.MethodPost, "api/v2/write", url.Values{"org": {b.org}, "bucket": {b.bucket}, "precision": {"ns"}}, []byte("#\n"), "text/plain")
	if err != nil {
		return fmt.Errorf("metrics cannot be written: %w", err)
	}
	return usable(ctx, b)
}
