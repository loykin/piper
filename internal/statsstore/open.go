package statsstore

import (
	"context"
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
	URL   string
	Login Login
	// AutoCreate makes what the store needs when it is not there.
	AutoCreate bool
}

type Fallback struct {
	Metrics      MetricBackend
	Capabilities Capabilities
	Close        func() error
}

// Validate checks stats.metrics. How long an external store keeps metrics is a
// matter of that store: each has a policy of its own kind for it.
func Validate(rawURL string, retention time.Duration) error {
	if retention < 0 {
		return fmt.Errorf("stats.metrics.retention must not be negative")
	}
	if strings.TrimSpace(rawURL) == "" {
		return nil
	}
	if retention > 0 {
		return fmt.Errorf("stats.metrics.retention is for metrics in Piper's own database; with stats.metrics.url, set how long they are kept in that store and remove it here")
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
	if err := Validate(config.Metrics.URL, 0); err != nil {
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
	var b externalBackend
	var err error
	switch schemeOf(c.URL) {
	case "elasticsearch":
		b, err = openElasticsearch(c.URL, c.Login, c.AutoCreate)
	case "clickhouse":
		b, err = openClickHouse(c.URL, c.Login, c.AutoCreate)
	case "influxdb":
		b, err = openInfluxDB(c.URL, c.Login)
	default:
		err = fmt.Errorf("unsupported metric statistics backend")
	}
	if err != nil {
		return nil, err
	}
	if err = b.check(context.Background()); err != nil {
		return nil, err
	}
	return b, nil
}
