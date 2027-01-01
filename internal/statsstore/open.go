package statsstore

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

type Config struct {
	SpoolDir      string
	SpoolMaxBytes int64
	Metrics       BackendConfig
}

type BackendConfig struct {
	URL             string
	Login           Login
	Retention       time.Duration
	ManageRetention bool
}

type Fallback struct {
	Metrics      MetricBackend
	Capabilities Capabilities
	Close        func() error
}

// ValidateBackendURL checks stats.metrics.url.
func ValidateBackendURL(rawURL string) error {
	if strings.TrimSpace(rawURL) == "" {
		return nil
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return fmt.Errorf("stats.metrics.url must be an absolute backend URL")
	}
	if u.User != nil {
		return fmt.Errorf("stats.metrics.url must not contain a password; use stats.metrics.username and password, or token")
	}
	scheme := strings.ToLower(u.Scheme)
	switch strings.TrimSuffix(scheme, "+https") {
	case "elasticsearch", "clickhouse", "influxdb":
	default:
		return fmt.Errorf("stats.metrics.url has unsupported scheme %q", u.Scheme)
	}
	for key := range u.Query() {
		lower := strings.ToLower(key)
		if strings.Contains(lower, "token") || strings.Contains(lower, "password") || strings.Contains(lower, "secret") || strings.Contains(lower, "api_key") {
			return fmt.Errorf("stats.metrics.url query must not contain the secret field %q; use stats.metrics.password or token", key)
		}
	}
	return nil
}

func Open(config Config, fallback Fallback) (*Store, error) {
	if fallback.Metrics == nil {
		return nil, fmt.Errorf("a statistics metric fallback is required")
	}
	if err := ValidateBackendURL(config.Metrics.URL); err != nil {
		return nil, err
	}
	if config.Metrics.URL == "" {
		return NewStore(fallback.Metrics, fallback.Capabilities, fallback.Close), nil
	}
	metrics, err := openMetricBackend(config.Metrics)
	if err != nil {
		return nil, fmt.Errorf("open stats.metrics backend: %w", err)
	}
	if config.SpoolDir == "" {
		return nil, fmt.Errorf("stats.spool.dir is required when an external statistics backend is configured")
	}
	spool, err := openDiskSpool(filepath.Clean(config.SpoolDir), config.SpoolMaxBytes)
	if err != nil {
		return nil, err
	}
	wrapped := newSpooledBackend(metrics, spool)
	capabilities := Capabilities{MetricsBackend: schemeOf(config.Metrics.URL)}
	store := NewStore(wrapped, capabilities, func() error {
		wrapped.close()
		if fallback.Close != nil {
			return fallback.Close()
		}
		return nil
	})
	store.healthFn = wrapped.health
	return store, nil
}

func schemeOf(raw string) string {
	parsed, _ := url.Parse(raw)
	return strings.TrimSuffix(strings.ToLower(parsed.Scheme), "+https")
}
func openMetricBackend(c BackendConfig) (MetricBackend, error) {
	switch schemeOf(c.URL) {
	case "elasticsearch":
		return openElasticsearch(c.URL, c.Login, c.Retention, c.ManageRetention)
	case "clickhouse":
		return openClickHouse(c.URL, c.Login, c.Retention, c.ManageRetention)
	case "influxdb":
		return openInfluxDB(c.URL, c.Login, c.Retention, c.ManageRetention)
	default:
		return nil, fmt.Errorf("unsupported metric statistics backend")
	}
}
