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
	b, err := openElasticsearch(backendURL(server.URL, "elasticsearch", "piper"), Login{Token: "secret"}, true)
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
	b, err := openElasticsearch(backendURL(server.URL, "elasticsearch", "piper"), Login{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = b.PurgeProjectMetrics(context.Background(), "project-a"); err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 1 || deleted[0] != "/piper-metrics*/_delete_by_query" {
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
		} else if !strings.HasPrefix(q, "CREATE") {
			t.Errorf("unexpected query=%s", q)
		}
	}))
	defer server.Close()
	b, err := openClickHouse(backendURL(server.URL, "clickhouse", "db?metrics_table=metrics"), Login{}, true)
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
		if strings.HasPrefix(query, "DELETE FROM") {
			deletes = append(deletes, query)
		}
	}))
	defer server.Close()
	b, err := openClickHouse(backendURL(server.URL, "clickhouse", "stats?metrics_table=metric_rows"), Login{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = b.PurgeProjectMetrics(context.Background(), "project-a"); err != nil {
		t.Fatal(err)
	}
	if len(deletes) != 1 || !strings.Contains(deletes[0], "DELETE FROM stats.metric_rows WHERE") {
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
	b, err := openInfluxDB(backendURL(server.URL, "influxdb", "piper?org=acme"), Login{Token: "token-value"})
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
		if err := Validate(url, 0); err == nil {
			t.Errorf("accepted %s", url)
		}
	}
	if err := Validate("influxdb+https://host/bucket?org=acme", 0); err != nil {
		t.Fatal(err)
	}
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
	b, err := openInfluxDB(backendURL(server.URL, "influxdb", "piper?org=acme"), Login{})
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

// What a store needs is made when it is not there, and left alone when it is: the
// operator may have added a policy to it. Without the mappings Elasticsearch
// splits a run ID into words, and no query finds it.
func TestElasticsearchLeavesItsTemplate(t *testing.T) {
	for _, there := range []bool{false, true} {
		var put string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/_index_template/piper-metrics-template" {
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			}
			if r.Method == http.MethodPut {
				data, _ := io.ReadAll(r.Body)
				put = string(data)
			} else if !there {
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		if _, err := openElasticsearch(backendURL(server.URL, "elasticsearch", "piper"), Login{}, true); err != nil {
			t.Fatal(err)
		}
		server.Close()
		if strings.Contains(put, `"run_id":{"type":"keyword"}`) == there {
			t.Errorf("template there: %v, written: %s", there, put)
		}
	}
}

func TestElasticsearchWeeks(t *testing.T) {
	b := &elasticsearchBackend{metricsIndex: "piper-metrics", weekly: true}
	for at, want := range map[string]string{
		"2027-01-01T00:00:00Z": "2026.12.28", "2027-01-03T23:59:59Z": "2026.12.28",
		"2027-01-04T00:00:00Z": "2027.01.04", "2027-01-04T08:00:00+09:00": "2026.12.28",
	} {
		ts, err := time.Parse(time.RFC3339, at)
		if err != nil {
			t.Fatal(err)
		}
		if got := b.writeIndex(ts); got != "piper-metrics-"+want {
			t.Errorf("%s is in %s", at, got)
		}
	}
}

// Without auto_create a store is used as the operator made it.
func TestWithoutAutoCreateNothingIsMade(t *testing.T) {
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = append(asked, r.URL.Path+string(body))
		_, _ = io.WriteString(w, "{}")
	}))
	defer server.Close()
	if _, err := openClickHouse(backendURL(server.URL, "clickhouse", "stats"), Login{}, false); err != nil {
		t.Fatal(err)
	}
	b, err := openElasticsearch(backendURL(server.URL, "elasticsearch", "piper"), Login{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) > 0 {
		t.Fatalf("asked %q", asked)
	}
	// The name may be an alias, which takes writes under that name only.
	if err = b.AppendMetrics(context.Background(), []MetricPoint{{EventID: "e", Ts: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	if _, err = b.QueryMetrics(context.Background(), MetricQuery{}); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 || !strings.Contains(asked[0], `"_index":"piper-metrics"`) || !strings.HasPrefix(asked[1], "/piper-metrics/_search") {
		t.Fatalf("asked %q", asked)
	}
}

// How long an external store keeps metrics is set there.
func TestRetentionIsOfTheBuiltInDatabase(t *testing.T) {
	for _, c := range []struct {
		url string
		ttl time.Duration
		ok  bool
	}{{"", time.Hour, true}, {"", -1, false}, {"clickhouse://host", 0, true}, {"clickhouse://host", time.Hour, false}} {
		if err := Validate(c.url, c.ttl); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c, err)
		}
	}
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
		b, err := openInfluxDB(backendURL(server.URL, "influxdb", "piper?org=acme"), Login{})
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
	b, err := openElasticsearch(backendURL(server.URL, "elasticsearch", "piper"), Login{}, true)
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
		case strings.HasPrefix(r.URL.Query().Get("query"), "DELETE FROM"):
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
	click, err := openClickHouse(backendURL(server.URL, "clickhouse", "db?metrics_table=m"), Login{}, true)
	if err != nil {
		t.Fatal(err)
	}
	elastic, err := openElasticsearch(backendURL(server.URL, "elasticsearch", "piper"), Login{}, true)
	if err != nil {
		t.Fatal(err)
	}
	influx, err := openInfluxDB(backendURL(server.URL, "influxdb", "piper?org=acme"), Login{Token: "x"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name    string
		backend MetricBackend
		want    []string
	}{
		{"clickhouse", click, []string{`DELETE FROM db.m WHERE project_id='p' AND run_id IN ('a','b\\\' OR 1=1')`}},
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
