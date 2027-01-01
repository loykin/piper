package statsstore

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func backendURL(serverURL, scheme, suffix string) string {
	u, _ := url.Parse(serverURL)
	u.Scheme = scheme
	parts := strings.SplitN(suffix, "?", 2)
	u.Path = parts[0]
	if len(parts) == 2 {
		u.RawQuery = parts[1]
	}
	return u.String()
}

func TestElasticsearchAdapterBulkSearchAndCredential(t *testing.T) {
	var mu sync.Mutex
	var bulk string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("authorization=%q", got)
		}
		switch {
		case r.URL.Path == "/_bulk":
			data, _ := io.ReadAll(r.Body)
			mu.Lock()
			bulk = string(data)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"errors":false}`))
		case strings.HasSuffix(r.URL.Path, "/_search"):
			_, _ = w.Write([]byte(`{"hits":{"hits":[{"_source":{"id":7,"event_id":"e7","project_id":"p","run_id":"r","step_name":"s","ts":"2026-08-27T00:00:00Z","key":"loss","value":0.5}}]}}`))
		case strings.HasPrefix(r.URL.Path, "/_index_template/"):
			// Field mappings are applied unconditionally on Open, regardless
			// of manage — see openElasticsearch.
			_, _ = w.Write([]byte(`{}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	b, err := openElasticsearch(backendURL(server.URL, "elasticsearch", "piper"), Login{Token: "secret"}, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	point := MetricPoint{ID: 7, EventID: "e7", ProjectID: "p", RunID: "r", StepName: "s", Ts: time.Date(2026, 8, 27, 0, 0, 0, 0, time.UTC), Key: "loss", Value: .5}
	if err = b.AppendMetrics(context.Background(), []MetricPoint{point}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	gotBulk := bulk
	mu.Unlock()
	if !strings.Contains(gotBulk, `"_id":"e7"`) || !strings.Contains(gotBulk, `"project_id":"p"`) {
		t.Fatalf("bulk=%s", gotBulk)
	}
	page, err := b.QueryMetrics(context.Background(), MetricQuery{ProjectID: "p", RunID: "r", StepName: "s", Limit: 10})
	if err != nil || len(page.Points) != 1 || page.Points[0].EventID != "e7" {
		t.Fatalf("page=%+v err=%v", page, err)
	}
}

func TestElasticsearchPurgesTheProjectsMetrics(t *testing.T) {
	var deleted []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_delete_by_query") {
			deleted = append(deleted, r.URL.Path)
			if r.URL.Query().Get("ignore_unavailable") != "true" {
				t.Errorf("missing ignore_unavailable: %s", r.URL.RawQuery)
			}
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	b, err := openElasticsearch(backendURL(server.URL, "elasticsearch", "piper"), Login{}, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = b.PurgeProjectMetrics(context.Background(), "project-a"); err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 1 || deleted[0] != "/piper-metrics/_delete_by_query" {
		t.Fatalf("metric purge paths = %v", deleted)
	}
}

func TestClickHouseAdapterUsesJSONEachRowAndBoundedQuery(t *testing.T) {
	var inserts, selects int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		if strings.HasPrefix(q, "INSERT") {
			inserts++
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), `"event_id":"m1"`) {
				t.Errorf("insert=%s", body)
			}
		} else if strings.HasPrefix(q, "SELECT") {
			selects++
			if !strings.Contains(q, "LIMIT 3") || !strings.Contains(q, "project_id='p'") {
				t.Errorf("query=%s", q)
			}
			_, _ = w.Write([]byte(`{"data":[{"id":1,"event_id":"m1","project_id":"p","run_id":"r","step_name":"s","key":"loss","value":0.5,"ts":"2026-08-27T00:00:00Z"}]}`))
		} else if strings.HasPrefix(q, "CREATE") {
			// Database/table creation always runs on Open, regardless of
			// manage — see openClickHouse.
		} else {
			t.Errorf("unexpected query=%s", q)
		}
	}))
	defer server.Close()
	b, err := openClickHouse(backendURL(server.URL, "clickhouse", "db?metrics_table=metrics"), Login{}, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	point := MetricPoint{ID: 1, EventID: "m1", ProjectID: "p", RunID: "r", StepName: "s", Key: "loss", Value: .5, Ts: time.Now()}
	if err = b.AppendMetrics(context.Background(), []MetricPoint{point}); err != nil {
		t.Fatal(err)
	}
	page, err := b.QueryMetrics(context.Background(), MetricQuery{ProjectID: "p", RunID: "r", StepName: "s", Limit: 2})
	if err != nil || len(page.Points) != 1 || inserts != 1 || selects != 1 {
		t.Fatalf("page=%+v inserts=%d selects=%d err=%v", page, inserts, selects, err)
	}
}

func TestClickHousePurgesTheProjectsMetrics(t *testing.T) {
	var deletes []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query().Get("query")
		if strings.HasPrefix(query, "ALTER TABLE") {
			deletes = append(deletes, query)
		}
	}))
	defer server.Close()
	b, err := openClickHouse(backendURL(server.URL, "clickhouse", "stats?metrics_table=metric_rows"), Login{}, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = b.PurgeProjectMetrics(context.Background(), "project-a"); err != nil {
		t.Fatal(err)
	}
	if len(deletes) != 1 || !strings.Contains(deletes[0], "ALTER TABLE stats.metric_rows DELETE") {
		t.Fatalf("metric purge queries = %v", deletes)
	}
}

func TestInfluxAdapterWritesLineProtocolWithoutURLSecrets(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/write" {
			t.Errorf("path=%s", r.URL.Path)
		}
		if r.URL.Query().Get("org") != "acme" || r.URL.Query().Get("bucket") != "piper" {
			t.Errorf("query=%s", r.URL.RawQuery)
		}
		if r.Header.Get("Authorization") != "Token token-value" {
			t.Errorf("auth=%q", r.Header.Get("Authorization"))
		}
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `event_id="e1"`) {
			t.Errorf("body=%s", body)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	b, err := openInfluxDB(backendURL(server.URL, "influxdb", "piper?org=acme"), Login{Token: "token-value"}, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	err = b.AppendMetrics(context.Background(), []MetricPoint{{ID: 1, EventID: "e1", ProjectID: "p", RunID: "r", StepName: "s", Key: "loss", Value: 1, Ts: time.Now()}})
	if err != nil {
		t.Fatal(err)
	}
}

func TestBackendURLValidationRejectsLokiAndSecrets(t *testing.T) {
	for _, url := range []string{"loki://host/x", "elasticsearch://user:pass@host/x", "influxdb://host/b?org=o&token=secret"} {
		if err := ValidateBackendURL(url); err == nil {
			t.Errorf("accepted %s", url)
		}
	}
	if err := ValidateBackendURL("influxdb+https://host/bucket?org=acme"); err != nil {
		t.Fatal(err)
	}
}

func TestManagedRetentionConfiguresNativePolicies(t *testing.T) {
	t.Run("elasticsearch-ilm", func(t *testing.T) {
		var paths []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			_, _ = w.Write([]byte(`{}`))
		}))
		defer server.Close()
		_, err := openElasticsearch(backendURL(server.URL, "elasticsearch", "piper"), Login{}, 48*time.Hour, true)
		if err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(paths, " ")
		for _, want := range []string{"/_ilm/policy/piper-metrics-retention", "/_index_template/piper-metrics-template"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("paths=%v missing %s", paths, want)
			}
		}
	})
	t.Run("clickhouse-ttl", func(t *testing.T) {
		var queries []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { queries = append(queries, r.URL.Query().Get("query")) }))
		defer server.Close()
		_, err := openClickHouse(backendURL(server.URL, "clickhouse", "db"), Login{}, 2*time.Hour, true)
		if err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(queries, " ")
		if !strings.Contains(joined, "TTL toDateTime(ts) + INTERVAL 7200 SECOND") {
			t.Fatalf("queries=%v", queries)
		}
	})
	t.Run("influx-bucket-retention", func(t *testing.T) {
		var patched string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`{"buckets":[{"id":"bucket-id"}]}`))
				return
			}
			if r.Method == http.MethodPatch {
				data, _ := io.ReadAll(r.Body)
				patched = string(data)
				return
			}
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}))
		defer server.Close()
		_, err := openInfluxDB(backendURL(server.URL, "influxdb", "piper?org=acme&org_id=org-id"), Login{Token: "secret"}, 3*time.Hour, true)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(patched, `"everySeconds":10800`) {
			t.Fatalf("patch=%s", patched)
		}
	})
}

// A point InfluxDB never takes is dropped and the others are written; what a
// later try may mend is an error, so that the spool sends it again.
func TestInfluxDropsWhatItNeverTakes(t *testing.T) {
	var body string
	answer := http.StatusNoContent
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		body = string(data)
		w.WriteHeader(answer)
	}))
	defer server.Close()
	b, err := openInfluxDB(backendURL(server.URL, "influxdb", "piper?org=acme"), Login{}, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	var points []MetricPoint
	for i, key := range []string{"first", `end\`, "a\nb", "", strings.Repeat("k", 70000), "last"} {
		points = append(points, MetricPoint{ID: int64(i + 1), ProjectID: "p", RunID: "r", StepName: "s", Key: key, Ts: time.Now()})
	}
	if err = b.AppendMetrics(context.Background(), points); err != nil {
		t.Fatal(err)
	}
	if strings.Count(body, "\n") != 2 || !strings.Contains(body, "key=first ") || !strings.Contains(body, "key=last ") {
		t.Fatalf("written: %.300s", body)
	}
	body = ""
	if err = b.AppendMetrics(context.Background(), points[1:3]); err != nil || body != "" {
		t.Fatalf("nothing to write: %q %v", body, err)
	}
	for code, dropped := range map[int]bool{422: true, 400: false, 401: false, 404: false, 429: false, 503: false} {
		answer = code
		if err = b.AppendMetrics(context.Background(), points[:1]); (err == nil) != dropped {
			t.Errorf("HTTP %d: %v", code, err)
		}
	}
}

// InfluxDB answers 404, not an empty list, when no bucket has the name.
func TestInfluxCreatesMissingBucket(t *testing.T) {
	var created string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		data, _ := io.ReadAll(r.Body)
		created = r.Method + string(data)
	}))
	defer server.Close()
	if _, err := openInfluxDB(backendURL(server.URL, "influxdb", "piper?org=acme&org_id=org-id"), Login{Token: "secret"}, 3*time.Hour, true); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created, "POST") || !strings.Contains(created, `"name":"piper"`) || !strings.Contains(created, `"everySeconds":10800`) {
		t.Fatalf("created %s", created)
	}
}

// TestSchemaSetupIsUnconditionalOnManage guards against a real live-testing
// regression: with manage (ManageRetention) false, Elasticsearch never
// applied its index template, so dynamic mapping turned project_id/run_id/
// step_name into analyzed "text" fields — the standard analyzer then splits
// a hyphenated UUID run_id into multiple tokens, silently breaking every
// term/range filter QueryMetrics relies on, even though writes
// kept succeeding. Symmetrically, ClickHouse never ran CREATE
// DATABASE/TABLE, so AppendMetrics failed outright with "Database
// ... does not exist". Both must set up schema/mappings unconditionally and
// gate only the retention policy (ILM policy / TTL clause) on manage.
func TestSchemaSetupIsUnconditionalOnManage(t *testing.T) {
	t.Run("elasticsearch-mapping-without-manage", func(t *testing.T) {
		var sawTemplate bool
		var templateBody string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/_ilm/policy/") {
				t.Errorf("ILM policy must not be created when manage=false, got %s", r.URL.Path)
			}
			if strings.HasPrefix(r.URL.Path, "/_index_template/") {
				sawTemplate = true
				data, _ := io.ReadAll(r.Body)
				templateBody = string(data)
			}
			_, _ = w.Write([]byte(`{}`))
		}))
		defer server.Close()
		_, err := openElasticsearch(backendURL(server.URL, "elasticsearch", "piper"), Login{}, 0, false)
		if err != nil {
			t.Fatal(err)
		}
		if !sawTemplate {
			t.Fatal("index template was not applied even though manage=false")
		}
		if !strings.Contains(templateBody, `"project_id":{"type":"keyword"}`) || !strings.Contains(templateBody, `"run_id":{"type":"keyword"}`) {
			t.Fatalf("template body missing keyword mappings: %s", templateBody)
		}
	})
	t.Run("clickhouse-tables-without-manage", func(t *testing.T) {
		var sawCreateTable, sawTTL bool
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query().Get("query")
			if strings.HasPrefix(q, "CREATE TABLE") {
				sawCreateTable = true
			}
			if strings.Contains(q, "TTL") {
				sawTTL = true
			}
		}))
		defer server.Close()
		_, err := openClickHouse(backendURL(server.URL, "clickhouse", "db"), Login{}, time.Hour, false)
		if err != nil {
			t.Fatal(err)
		}
		if !sawCreateTable {
			t.Fatal("tables were not created even though manage=false")
		}
		if sawTTL {
			t.Fatal("TTL clause must not be applied when manage=false")
		}
	})
}

func TestExternalStepFilterIsOptional(t *testing.T) {
	for _, step := range []string{"", "train"} {
		filtered := step != ""
		sql := chWhere("p", "r", step, 0, time.Time{}, time.Time{})
		if strings.Contains(sql, "step_name=") != filtered {
			t.Errorf("step %q: %s", step, sql)
		}
		query, err := json.Marshal(elasticQuery("p", "r", step, 0, nil, nil, 5, nil))
		if err != nil || strings.Contains(string(query), "step_name") != filtered {
			t.Errorf("step %q: %s, err=%v", step, query, err)
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var payload struct{ Query string }
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			if strings.Contains(payload.Query, "r.step_name") != filtered || !strings.Contains(payload.Query, `group() |> sort(columns:["id"]) |> limit`) {
				t.Errorf("step %q: %s", step, payload.Query)
			}
		}))
		defer server.Close()
		b, err := openInfluxDB(backendURL(server.URL, "influxdb", "piper?org=acme"), Login{}, 0, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.QueryMetrics(context.Background(), MetricQuery{ProjectID: "p", RunID: "r", StepName: step}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestElasticsearchIncompleteSearch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"_shards":{"failed":1},"hits":{"hits":[]}}`))
	}))
	defer server.Close()
	b, err := openElasticsearch(backendURL(server.URL, "elasticsearch", "piper"), Login{}, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = LatestMetrics(context.Background(), b, MetricQuery{ProjectID: "p", RunID: "r"}); !errors.Is(err, ErrBackendUnavailable) {
		t.Fatalf("partial search result: %v", err)
	}
}

// Every store is asked for exactly the runs named, whatever their names hold.
func TestAdaptersPurgeTheMetricsOfRuns(t *testing.T) {
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.HasPrefix(r.URL.Query().Get("query"), "ALTER TABLE"):
			asked = append(asked, r.URL.Query().Get("query"))
		case strings.HasSuffix(r.URL.Path, "/_delete_by_query"):
			asked = append(asked, string(body))
		case strings.HasSuffix(r.URL.Path, "/delete"):
			var in struct{ Predicate string }
			_ = json.Unmarshal(body, &in)
			asked = append(asked, in.Predicate)
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	click, err := openClickHouse(backendURL(server.URL, "clickhouse", "db?metrics_table=m"), Login{}, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	elastic, err := openElasticsearch(backendURL(server.URL, "elasticsearch", "piper"), Login{}, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	influx, err := openInfluxDB(backendURL(server.URL, "influxdb", "piper?org=acme"), Login{Token: "x"}, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name    string
		backend MetricBackend
		want    []string
	}{
		{"clickhouse", click, []string{`ALTER TABLE db.m DELETE WHERE project_id='p' AND run_id IN ('a','b\\\' OR 1=1')`}},
		{"elasticsearch", elastic, []string{`{"query":{"bool":{"filter":[{"term":{"project_id":"p"}},{"terms":{"run_id":["a","b\\' OR 1=1"]}}]}}}`}},
		{"influxdb", influx, []string{`_measurement="run_metrics" AND project_id="p" AND run_id="a"`, `_measurement="run_metrics" AND project_id="p" AND run_id="b\\' OR 1=1"`}},
	} {
		asked = nil
		if err := c.backend.PurgeRunMetrics(context.Background(), "p", []string{"a", `b\' OR 1=1`}); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		if len(asked) != len(c.want) {
			t.Errorf("%s asked %q", c.name, asked)
			continue
		}
		for i := range asked {
			if !strings.HasPrefix(strings.TrimSpace(asked[i]), c.want[i]) {
				t.Errorf("%s asked\n%s\nwant\n%s", c.name, asked[i], c.want[i])
			}
		}
	}
}
