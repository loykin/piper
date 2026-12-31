package statsstore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var clickhouseIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type clickhouseBackend struct {
	http                   *httpBackend
	database, metricsTable string
}

func openClickHouse(rawURL string, credential map[string]string, retention time.Duration, manage bool) (*clickhouseBackend, error) {
	h, parsed, err := newHTTPBackend(rawURL, credential)
	if err != nil {
		return nil, err
	}
	database := strings.Trim(parsed.Path, "/")
	if database == "" {
		database = "default"
	}
	q := parsed.Query()
	metrics := q.Get("metrics_table")
	if metrics == "" {
		metrics = q.Get("table")
	}
	if metrics == "" {
		metrics = "piper_run_metrics"
	}
	for _, v := range []string{database, metrics} {
		if !clickhouseIdentifier.MatchString(v) {
			return nil, fmt.Errorf("invalid ClickHouse database or table identifier %q", v)
		}
	}
	h.base.Path = ""
	b := &clickhouseBackend{http: h, database: database, metricsTable: metrics}
	// Database/table creation always runs, independent of manage
	// (ManageRetention) — without it, AppendMetrics fails outright
	// ("Database ... does not exist") whenever an operator points
	// stats.metrics.url at ClickHouse without also opting into Piper-managed
	// retention. Only the TTL clause itself — which governs automatic row
	// expiry, not table existence — is conditional on manage. ts is
	// DateTime64(9,'UTC'); ClickHouse's TTL clause rejects an expression
	// that evaluates to DateTime64 ("TTL expression result column should
	// have DateTime or Date type"), so the column must be downcast to
	// DateTime with toDateTime() before adding the interval.
	ttl := ""
	if manage && retention > 0 {
		ttl = fmt.Sprintf(" TTL toDateTime(ts) + INTERVAL %d SECOND", int64(retention.Seconds()))
	}
	statements := []string{
		fmt.Sprintf("CREATE DATABASE IF NOT EXISTS %s", database),
		fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s.%s (id Int64,event_id String,project_id String,run_id String,step_name String,key String,value Float64,ts DateTime64(9,'UTC')) ENGINE=ReplacingMergeTree ORDER BY (project_id,run_id,step_name,id,event_id)%s", database, metrics, ttl),
	}
	if manage && retention > 0 {
		statements = append(statements, fmt.Sprintf("ALTER TABLE %s.%s MODIFY TTL toDateTime(ts) + INTERVAL %d SECOND", database, metrics, int64(retention.Seconds())))
	}
	for _, stmt := range statements {
		if _, err := h.request(context.Background(), http.MethodPost, "", url.Values{"query": {stmt}}, nil, "text/plain"); err != nil {
			return nil, err
		}
	}
	return b, nil
}

func (b *clickhouseBackend) AppendMetrics(ctx context.Context, points []MetricPoint) error {
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	for _, v := range points {
		row := map[string]any{"id": v.ID, "event_id": v.EventID, "project_id": v.ProjectID, "run_id": v.RunID, "step_name": v.StepName, "key": v.Key, "value": v.Value, "ts": v.Ts.UTC().Format("2006-01-02 15:04:05.999999999")}
		if err := enc.Encode(row); err != nil {
			return err
		}
	}
	query := fmt.Sprintf("INSERT INTO %s.%s FORMAT JSONEachRow", b.database, b.metricsTable)
	_, err := b.http.request(ctx, http.MethodPost, "", url.Values{"query": {query}}, body.Bytes(), "application/x-ndjson")
	return err
}

func chQuote(value string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(value, `\`, `\\`), "'", `\'`) + "'"
}
func chWhere(projectID, runID, step string, after int64, since, until time.Time) string {
	parts := []string{"project_id=" + chQuote(projectID), "run_id=" + chQuote(runID), "id>" + strconv.FormatInt(after, 10)}
	if step != "" {
		parts = append(parts, "step_name="+chQuote(step))
	}
	if !since.IsZero() {
		parts = append(parts, "ts>=parseDateTime64BestEffort("+chQuote(since.UTC().Format(time.RFC3339Nano))+")")
	}
	if !until.IsZero() {
		parts = append(parts, "ts<=parseDateTime64BestEffort("+chQuote(until.UTC().Format(time.RFC3339Nano))+")")
	}
	return strings.Join(parts, " AND ")
}
func (b *clickhouseBackend) query(ctx context.Context, table, where string, limit int, out any) error {
	sql := fmt.Sprintf("SELECT * FROM %s.%s FINAL WHERE %s ORDER BY id ASC LIMIT %d FORMAT JSON", b.database, table, where, NormalizeLimit(limit)+1)
	// ClickHouse's JSON output format quotes Int64/UInt64 values as strings by
	// default (to protect JS float precision), which breaks unmarshaling
	// straight into MetricPoint's int64 id field — disable that.
	data, err := b.http.request(ctx, http.MethodPost, "", url.Values{"query": {sql}, "date_time_output_format": {"iso"}, "output_format_json_quote_64bit_integers": {"0"}}, nil, "text/plain")
	if err != nil {
		return err
	}
	var response struct {
		Data json.RawMessage `json:"data"`
	}
	if err = json.Unmarshal(data, &response); err != nil {
		return err
	}
	return json.Unmarshal(response.Data, out)
}
func (b *clickhouseBackend) QueryMetrics(ctx context.Context, q MetricQuery) (MetricPage, error) {
	after, err := MetricIDFromCursor(q.Cursor, q)
	if err != nil {
		return MetricPage{}, err
	}
	where := chWhere(q.ProjectID, q.RunID, q.StepName, after, q.Since, q.Until)
	if len(q.Keys) > 0 {
		quoted := make([]string, len(q.Keys))
		for i, k := range q.Keys {
			quoted[i] = chQuote(k)
		}
		where += " AND key IN (" + strings.Join(quoted, ",") + ")"
	}
	var points []MetricPoint
	if err = b.query(ctx, b.metricsTable, where, q.Limit, &points); err != nil {
		return MetricPage{}, err
	}
	return metricPageFrom(points, q), nil
}
func (b *clickhouseBackend) PurgeProjectMetrics(ctx context.Context, projectID string) error {
	return b.purge(ctx, b.metricsTable, "project_id="+chQuote(projectID))
}
func (b *clickhouseBackend) PurgeRunMetrics(ctx context.Context, projectID string, runIDs []string) error {
	quoted := make([]string, len(runIDs))
	for i, id := range runIDs {
		quoted[i] = chQuote(id)
	}
	return b.purge(ctx, b.metricsTable, "project_id="+chQuote(projectID)+" AND run_id IN ("+strings.Join(quoted, ",")+")")
}
func (b *clickhouseBackend) purge(ctx context.Context, table, where string) error {
	sql := fmt.Sprintf("ALTER TABLE %s.%s DELETE WHERE %s", b.database, table, where)
	_, err := b.http.request(ctx, http.MethodPost, "", url.Values{"query": {sql}}, nil, "text/plain")
	return err
}
