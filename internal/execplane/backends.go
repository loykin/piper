package execplane

import (
	"context"
	"net/url"
	"time"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/redact"
	"github.com/loykin/piper/internal/statsstore"
)

// Backend health states, shared by every backend a Member reports.
const (
	BackendHealthy     = "healthy"
	BackendDegraded    = "degraded"
	BackendUnreachable = "unreachable"
)

// artifactStoreCheckTimeout bounds the artifact store health check.
const artifactStoreCheckTimeout = 5 * time.Second

// BackendHealth is the current state of one backend. Message never carries a
// secret: it is redacted by the constructor that fills it.
type BackendHealth struct {
	State   string `json:"state"` // healthy | degraded | unreachable
	Message string `json:"message"`
}

// MemberBackends is the body of GET /system/backends: the backends this
// Member runs with and their health. The backends are deploy-time
// configuration (the Member's storage: and stats: blocks, applied on
// restart); this view only reports them.
type MemberBackends struct {
	ArtifactStore ArtifactStoreStatus `json:"artifact_store"`
	Stats         StatsStatus         `json:"stats"`
}

// ArtifactStoreStatus is the artifact store this Member runs with.
type ArtifactStoreStatus struct {
	Backend string `json:"backend"` // file | s3 | http | https
	// URL is the running store's URL, redacted: storage.url, or
	// file://<output_dir>/store for the built-in store.
	URL string `json:"url"`
	// BuiltIn reports that storage.url is unset.
	BuiltIn       bool          `json:"built_in"`
	CredentialRef string        `json:"credential_ref"`
	TokenSet      bool          `json:"token_set"`
	Health        BackendHealth `json:"health"`
}

// StatsStatus is what the Member's statistics backends support and their
// health. It is the body of GET /stats/capabilities (project viewers, for
// the Log Viewer's degraded notice) and the stats part of MemberBackends;
// newStatsStatus is its only constructor.
type StatsStatus struct {
	LogsBackend     string        `json:"logs_backend"`
	MetricsBackend  string        `json:"metrics_backend"`
	FullTextSearch  bool          `json:"full_text_search"`
	TimeRange       bool          `json:"time_range"`
	MetricKeyFilter bool          `json:"metric_key_filter"`
	PendingBytes    int64         `json:"pending_bytes"`
	Health          BackendHealth `json:"health"`
}

// Backends reports this Member's artifact store and statistics backends.
func (p *App) Backends(ctx context.Context) MemberBackends {
	return MemberBackends{
		ArtifactStore: p.artifactStoreStatus(ctx),
		Stats:         p.statsStatus(),
	}
}

func (p *App) statsStatus() StatsStatus {
	return newStatsStatus(p.stats.Capabilities, p.stats.Health())
}

// newStatsStatus builds the API shape of a statistics store's capabilities
// and health. A store that still accepts writes (spooling, or serving from
// the local database) is degraded; one that is not healthy and not
// degraded is unreachable.
func newStatsStatus(c statsstore.Capabilities, h statsstore.Health) StatsStatus {
	state := BackendHealthy
	switch {
	case h.Degraded:
		state = BackendDegraded
	case !h.Healthy:
		state = BackendUnreachable
	}
	return StatsStatus{
		LogsBackend:     c.LogsBackend,
		MetricsBackend:  c.MetricsBackend,
		FullTextSearch:  c.FullTextSearch,
		TimeRange:       c.TimeRange,
		MetricKeyFilter: c.MetricKeyFilter,
		PendingBytes:    h.PendingBytes,
		Health:          BackendHealth{State: state, Message: redact.String(h.LastError)},
	}
}

// artifactStoreStatus reports the running store and checks it with one
// bounded List of the projects root (one level, so the cost does not grow
// with the store's contents).
func (p *App) artifactStoreStatus(ctx context.Context) ArtifactStoreStatus {
	cfg := p.cfg.Storage
	status := ArtifactStoreStatus{
		Backend:       storageScheme(p.storageURL),
		URL:           redactStorageURL(p.storageURL),
		BuiltIn:       cfg.URL == "",
		CredentialRef: cfg.CredentialRef,
		TokenSet:      cfg.Token != "",
		Health:        BackendHealth{State: BackendHealthy},
	}
	checkCtx, cancel := context.WithTimeout(ctx, artifactStoreCheckTimeout)
	defer cancel()
	if _, err := p.store.List(checkCtx, objectkey.Projects(), "/"); err != nil {
		status.Health = BackendHealth{
			State:   BackendUnreachable,
			Message: redact.Values(err.Error(), storageSecrets(p.storageURL, cfg.Token)),
		}
	}
	return status
}

// storageSecrets lists the secret values a storage URL and token carry, so
// an error message that echoes them can be redacted.
func storageSecrets(rawURL, token string) []string {
	secrets := []string{token}
	u, err := url.Parse(rawURL)
	if err != nil {
		return secrets
	}
	if pw, ok := u.User.Password(); ok {
		secrets = append(secrets, pw)
	}
	q := u.Query()
	for _, key := range []string{"accessKey", "secretKey", "sessionToken"} {
		secrets = append(secrets, q.Get(key))
	}
	return secrets
}

func storageScheme(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Scheme
}
