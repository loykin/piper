package statsstore

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

// ErrCredentialUnresolved marks an Open failure that came specifically from
// resolving stats.metrics.credential_ref, as opposed to a
// config-shape validation error or a reachable-but-erroring backend. It
// exists so a caller (piper.New) can tell "the credential row referenced by
// config is gone" apart from other Open failures via errors.Is — that
// specific case is very often a DB/PVC recovery that lost the credential
// row while config still references it (docs/design/log-metric-storage-backend.md
// §4's two-step bootstrap sequencing exists for the opposite direction: a
// credential introduced before its consumer, not a consumer that outlived
// its credential), and a caller may reasonably decide to degrade instead of
// refusing to start — otherwise there is no way back in to fix it.
var ErrCredentialUnresolved = errors.New("statsstore: credential_ref could not be resolved")

type Config struct {
	SpoolDir      string
	SpoolMaxBytes int64
	Metrics       BackendConfig
	Resolve       CredentialResolver
}

type BackendConfig struct {
	URL             string
	CredentialRef   string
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
		return fmt.Errorf("stats.metrics.url must not contain credentials; use credential_ref")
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
			return fmt.Errorf("stats.metrics.url query must not contain secret field %q; use credential_ref", key)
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
	credential := map[string]string{}
	if ref := config.Metrics.CredentialRef; ref != "" {
		if config.Resolve == nil {
			return nil, fmt.Errorf("credential resolver is required for statistics credential_ref")
		}
		var err error
		if credential, err = config.Resolve(context.Background(), ref); err != nil {
			return nil, fmt.Errorf("resolve stats.metrics credential_ref: %w: %w", ErrCredentialUnresolved, err)
		}
	}
	metrics, err := openMetricBackend(config.Metrics, credential)
	if err != nil {
		return nil, wrapBootstrapHint(err)
	}
	if config.SpoolDir == "" {
		return nil, fmt.Errorf("stats.spool.dir is required when an external statistics backend is configured")
	}
	spool, err := openDiskSpool(filepath.Clean(config.SpoolDir), config.SpoolMaxBytes)
	if err != nil {
		return nil, err
	}
	wrapped := newSpooledBackend(metrics, spool)
	capabilities := Capabilities{TimeRange: true, MetricKeyFilter: true, MetricsBackend: schemeOf(config.Metrics.URL)}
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

// NewDegradedStore builds a Store that serves metrics
// entirely from fallback (normally the local DB-backed metricstore Open itself
// falls back to whenever no external URL is configured) while its Health()
// permanently reports the given failure through the same
// Capabilities/Health API a live external-backend outage already uses. For
// a caller that decided a configured external backend must not block
// server startup (see ErrCredentialUnresolved) but still wants that
// decision visible to an admin rather than silently indistinguishable from
// "everything is fine."
func NewDegradedStore(fallback Fallback, lastError string) *Store {
	store := NewStore(fallback.Metrics, fallback.Capabilities, fallback.Close)
	store.healthFn = func() Health {
		return Health{Healthy: false, Degraded: true, LastError: lastError}
	}
	return store
}

// wrapBootstrapHint appends the two-step bootstrap order (docs/design/log-metric-storage-backend.md
// §4) to a failure connecting to a newly-configured external stats backend.
// A wrong/not-yet-provisioned credential surfaces here as a raw connection
// or HTTP auth error with no indication that piper.yaml's stats.metrics.url and
// stats.metrics.credential_ref must be introduced in two separate steps (create
// the credential first with the url still unset, restart, confirm it
// resolves, then set the url and restart again) — this failure mode is
// exactly what that sequencing exists to avoid, so surface it here where an
// operator will actually see it instead of only in the design doc.
func wrapBootstrapHint(err error) error {
	return fmt.Errorf("open stats.metrics backend: %w — if stats.metrics.url and stats.metrics.credential_ref were just introduced together, create/verify the credential first with stats.metrics.url left unset, restart, then set stats.metrics.url and restart again (docs/design/log-metric-storage-backend.md §4)", err)
}

func schemeOf(raw string) string {
	parsed, _ := url.Parse(raw)
	return strings.TrimSuffix(strings.ToLower(parsed.Scheme), "+https")
}
func openMetricBackend(c BackendConfig, credential map[string]string) (MetricBackend, error) {
	switch schemeOf(c.URL) {
	case "elasticsearch":
		return openElasticsearch(c.URL, credential, c.Retention, c.ManageRetention)
	case "clickhouse":
		return openClickHouse(c.URL, credential, c.Retention, c.ManageRetention)
	case "influxdb":
		return openInfluxDB(c.URL, credential, c.Retention, c.ManageRetention)
	default:
		return nil, fmt.Errorf("unsupported metric statistics backend")
	}
}
