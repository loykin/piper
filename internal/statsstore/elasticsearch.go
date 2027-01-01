package statsstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type elasticsearchBackend struct {
	http         *httpBackend
	metricsIndex string
	// weekly is whether every week has an index of its own. Without auto_create
	// metricsIndex is the operator's index or alias, used as it is.
	weekly bool
}

func openElasticsearch(rawURL string, login Login, autoCreate bool) (*elasticsearchBackend, error) {
	h, parsed, err := newHTTPBackend(rawURL, login)
	if err != nil {
		return nil, err
	}
	base := strings.Trim(parsed.Path, "/")
	if base == "" {
		base = "piper"
	}
	h.base.Path = ""
	b := &elasticsearchBackend{http: h, metricsIndex: base + "-metrics", weekly: autoCreate}
	if !autoCreate {
		return b, nil
	}
	// The index template holds the field mappings. Without it, Elasticsearch's
	// dynamic mapping turns project_id/run_id/step_name/key into analyzed
	// "text" fields instead of "keyword" — the standard analyzer then splits
	// a hyphenated run_id (a UUID) into multiple tokens, so every `term`/
	// `range` filter QueryMetrics relies on silently stops matching, even
	// though AppendMetrics keeps succeeding.
	index := b.metricsIndex
	mapping := map[string]any{"mappings": map[string]any{"properties": map[string]any{
		"id": map[string]string{"type": "long"}, "event_id": map[string]string{"type": "keyword"},
		"project_id": map[string]string{"type": "keyword"}, "run_id": map[string]string{"type": "keyword"},
		"step_name": map[string]string{"type": "keyword"}, "ts": map[string]string{"type": "date"},
		"key": map[string]string{"type": "keyword"}, "value": map[string]string{"type": "double"},
	}}}
	// One that is there may hold what the operator added to it, such as a policy.
	template := "_index_template/" + index + "-template"
	_, err = h.request(context.Background(), http.MethodGet, template, nil, nil, "")
	var status *statusError
	if errors.As(err, &status) && status.code == http.StatusNotFound {
		body, _ := jsonBody(map[string]any{"index_patterns": []string{index + "*"}, "template": mapping})
		_, err = h.request(context.Background(), http.MethodPut, template, nil, body, "application/json")
	}
	if err != nil {
		return nil, err
	}
	return b, nil
}

// writeIndex is where a point of ts goes. An index of a week, named by its Monday,
// lets a policy of the store drop old metrics whole.
func (b *elasticsearchBackend) writeIndex(ts time.Time) string {
	if !b.weekly {
		return b.metricsIndex
	}
	ts = ts.UTC()
	monday := ts.AddDate(0, 0, -(int(ts.Weekday())+6)%7)
	return b.metricsIndex + "-" + monday.Format("2006.01.02")
}

func (b *elasticsearchBackend) readIndex() string {
	if !b.weekly {
		return b.metricsIndex
	}
	return b.metricsIndex + "*"
}

func (b *elasticsearchBackend) AppendMetrics(ctx context.Context, points []MetricPoint) error {
	var body bytes.Buffer
	for _, point := range points {
		meta, _ := json.Marshal(map[string]any{"index": map[string]string{"_index": b.writeIndex(point.Ts), "_id": point.EventID}})
		row, _ := json.Marshal(point)
		body.Write(meta)
		body.WriteByte('\n')
		body.Write(row)
		body.WriteByte('\n')
	}
	data, err := b.http.request(ctx, http.MethodPost, "_bulk", url.Values{"refresh": {"wait_for"}}, body.Bytes(), "application/x-ndjson")
	if err != nil {
		return err
	}
	var response struct {
		Errors bool `json:"errors"`
	}
	if json.Unmarshal(data, &response) == nil && response.Errors {
		return fmt.Errorf("%w: elasticsearch bulk response contains failed items", ErrBackendUnavailable)
	}
	return nil
}

func elasticQuery(projectID, runID, stepName string, after int64, since, until any, limit int, extra []any) map[string]any {
	filters := []any{map[string]any{"term": map[string]string{"project_id": projectID}}, map[string]any{"term": map[string]string{"run_id": runID}}, map[string]any{"range": map[string]any{"id": map[string]any{"gt": after}}}}
	if stepName != "" {
		filters = append(filters, map[string]any{"term": map[string]string{"step_name": stepName}})
	}
	if t, ok := since.(interface {
		IsZero() bool
		Format(string) string
	}); ok && !t.IsZero() {
		filters = append(filters, map[string]any{"range": map[string]any{"ts": map[string]string{"gte": t.Format("2006-01-02T15:04:05.999999999Z07:00")}}})
	}
	if t, ok := until.(interface {
		IsZero() bool
		Format(string) string
	}); ok && !t.IsZero() {
		filters = append(filters, map[string]any{"range": map[string]any{"ts": map[string]string{"lte": t.Format("2006-01-02T15:04:05.999999999Z07:00")}}})
	}
	filters = append(filters, extra...)
	return map[string]any{"size": NormalizeLimit(limit) + 1, "sort": []any{map[string]string{"id": "asc"}}, "query": map[string]any{"bool": map[string]any{"filter": filters}}}
}

func (b *elasticsearchBackend) QueryMetrics(ctx context.Context, q MetricQuery) (MetricPage, error) {
	extra := []any{}
	if len(q.Keys) > 0 {
		extra = append(extra, map[string]any{"terms": map[string][]string{"key": q.Keys}})
	}
	after, err := MetricIDFromCursor(q.Cursor, q)
	if err != nil {
		return MetricPage{}, err
	}
	query := elasticQuery(q.ProjectID, q.RunID, q.StepName, after, q.Since, q.Until, q.Limit, extra)
	var response struct {
		TimedOut bool `json:"timed_out"`
		Shards   struct {
			Failed int `json:"failed"`
		} `json:"_shards"`
		Hits struct {
			Hits []struct {
				Source MetricPoint `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err = b.search(ctx, b.readIndex(), query, &response); err != nil {
		return MetricPage{}, err
	}
	if response.TimedOut || response.Shards.Failed > 0 {
		return MetricPage{}, ErrBackendUnavailable
	}
	points := make([]MetricPoint, len(response.Hits.Hits))
	for i := range points {
		points[i] = response.Hits.Hits[i].Source
	}
	return metricPageFrom(points, q), nil
}
func (b *elasticsearchBackend) search(ctx context.Context, index string, query any, out any) error {
	body, _ := jsonBody(query)
	// The first write makes the index; before it there is nothing to find.
	data, err := b.http.request(ctx, http.MethodPost, index+"/_search", url.Values{"ignore_unavailable": {"true"}}, body, "application/json")
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}
func (b *elasticsearchBackend) PurgeProjectMetrics(ctx context.Context, projectID string) error {
	return b.deleteByQuery(ctx, b.readIndex(), map[string]any{"term": map[string]string{"project_id": projectID}})
}
func (b *elasticsearchBackend) PurgeRunMetrics(ctx context.Context, projectID string, runIDs []string) error {
	return b.deleteByQuery(ctx, b.readIndex(), map[string]any{"bool": map[string]any{"filter": []any{
		map[string]any{"term": map[string]string{"project_id": projectID}}, map[string]any{"terms": map[string][]string{"run_id": runIDs}}}}})
}
func (b *elasticsearchBackend) deleteByQuery(ctx context.Context, index string, q any) error {
	body, _ := jsonBody(map[string]any{"query": q})
	_, err := b.http.request(ctx, http.MethodPost, index+"/_delete_by_query", url.Values{"conflicts": {"proceed"}, "ignore_unavailable": {"true"}}, body, "application/json")
	return err
}
