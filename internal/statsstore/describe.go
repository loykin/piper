package statsstore

import (
	"github.com/loykin/piper/internal/redact"
	"github.com/loykin/piper/internal/settings"
)

var backendNames = map[string]string{
	"sqlite": "SQLite, in the database", "postgres": "PostgreSQL, in the database",
	"elasticsearch": "Elasticsearch", "clickhouse": "ClickHouse", "influxdb": "InfluxDB",
}

// Describe tells where metrics are and what that place can do. One that still
// takes writes (it spools, or reads from the database) is degraded.
func (s *Store) Describe() ([]settings.Item, settings.Health) {
	c, h := s.Capabilities, s.Health()
	name := backendNames[c.MetricsBackend]
	if name == "" {
		name = c.MetricsBackend
	}
	health := settings.Health{State: settings.Healthy, Message: redact.String(h.LastError)}
	switch {
	case h.Degraded:
		health.State = settings.Degraded
	case !h.Healthy:
		health.State = settings.Unreachable
	}
	return []settings.Item{
		settings.Text("Kept In", name),
		settings.Flag("Can Read a Time Range", c.TimeRange),
		settings.Flag("Can Read Chosen Metrics", c.MetricKeyFilter),
		settings.Bytes("Waiting to Be Written", h.PendingBytes),
	}, health
}
