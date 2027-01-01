package statsstore

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A store that cannot be used stops the start, with the reason.
func TestUnusableStoreIsRefused(t *testing.T) {
	mapping := `"mappings":{"properties":{"id":{"type":"long"},"event_id":{"type":"keyword"},"project_id":{"type":"keyword"},"run_id":{"type":"keyword"},"step_name":{"type":"keyword"},"key":{"type":"keyword"},"value":{"type":"double"},"ts":{"type":"date"}}}`
	text := strings.Replace(mapping, `"run_id":{"type":"keyword"}`, `"run_id":{"type":"text"}`, 1)
	columns := `{"data":[{"name":"id","type":"Int64"},{"name":"event_id","type":"String"},{"name":"project_id","type":"LowCardinality(String)"},{"name":"run_id","type":"String"},{"name":"step_name","type":"String"},{"name":"key","type":"String"},{"name":"value","type":"Float64"},{"name":"ts","type":"DateTime64(9, 'UTC')"}]}`
	for _, c := range []struct {
		name, scheme, answer string
		code                 int
		want                 string // "" is usable
	}{
		{"index", "elasticsearch", `{"piper-metrics":{` + mapping + `}}`, 200, ""},
		{"alias of one", "elasticsearch", `{"a-1":{"aliases":{"piper-metrics":{}},` + mapping + `}}`, 200, ""},
		{"alias that writes", "elasticsearch", `{"a-1":{"aliases":{"piper-metrics":{"is_write_index":false}},` + mapping + `},"a-2":{"aliases":{"piper-metrics":{"is_write_index":true}},` + mapping + `}}`, 200, ""},
		{"alias that does not", "elasticsearch", `{"a-1":{"aliases":{"piper-metrics":{}},` + mapping + `},"a-2":{"aliases":{"piper-metrics":{}},` + mapping + `}}`, 200, "no alias with an index to write to"},
		{"data stream", "elasticsearch", `{".ds-piper-metrics-1":{"aliases":{},` + mapping + `}}`, 200, "is no index"},
		{"no index", "elasticsearch", `{}`, 404, "there is no index or alias piper-metrics"},
		{"text field", "elasticsearch", `{"piper-metrics":{` + text + `}}`, 200, "field run_id"},
		{"table", "clickhouse", columns, 200, ""},
		{"no table", "clickhouse", `{"data":[]}`, 200, "there is no table piper.piper_run_metrics"},
		{"other column", "clickhouse", strings.Replace(columns, "Float64", "Float32", 1), 200, "column value"},
		{"no login", "clickhouse", `no`, 403, "HTTP 403"},
		{"no bucket", "influxdb", `{"message":"bucket not found"}`, 404, "bucket not found"},
	} {
		t.Run(c.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/piper-metrics/_search" || strings.HasPrefix(r.URL.Query().Get("query"), "SELECT *") {
					_, _ = w.Write([]byte(`{"data":[]}`))
					return
				}
				w.WriteHeader(c.code)
				_, _ = w.Write([]byte(c.answer))
			}))
			defer server.Close()
			_, err := openMetricBackend(BackendConfig{URL: backendURL(server.URL, c.scheme, "piper?org=acme")})
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Errorf("error %v, want %q", err, c.want)
			}
		})
	}
}
