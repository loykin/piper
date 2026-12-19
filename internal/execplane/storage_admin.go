package execplane

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/loykin/piper/internal/storage"
)

// StorageSettingsView is a read-only diagnostic: the storage configuration
// the server booted with (the server config's storage: block) and the store
// it is running with. It never carries a secret: URLs are redacted
// (redactStorageURL) and the bearer token is reported only as set or not.
//
// The artifact storage backend (bucket/endpoint/region/which-backend) used
// to be live-editable through PUT /storage/settings, but that write path has
// been removed — see system.go. p.store (the actual running
// connection) is only ever built once at process start, so a live edit here
// never took effect until a manual restart, while every notebook-volume
// template snapshot, viewer, from_artifact/run:latest resolution, and past
// run's artifact download that references the *old* backend would become
// permanently unreachable the moment a restart picked up the new one — with
// no warning or migration path. That makes it the same class of setting as
// runtime.type or the server.db driver: deploy-time-only, edited in the server
// config's storage: block and applied by restarting the server, never live
// through this API. Only the named system credentials a backend's
// CredentialRef points at stay safely live-editable — same reasoning Airflow's own Connections
// feature uses.
type StorageSettingsView struct {
	Config    StorageConfigView  `json:"config"`
	Effective EffectiveStoreView `json:"effective"`
}

// StorageConfigView is the storage: block without its secrets.
type StorageConfigView struct {
	// URL is storage.url, redacted; empty when unset (the built-in store).
	URL string `json:"url"`
	// TokenSet reports whether storage.token is set; the token itself is
	// never returned.
	TokenSet      bool   `json:"token_set"`
	CredentialRef string `json:"credentialRef"`
}

// EffectiveStoreView is the store this server is running with.
type EffectiveStoreView struct {
	Backend string `json:"backend"` // s3 | file | http | https
	// URL is the running store's URL, redacted: storage.url, or
	// file://<server.data_dir>/store for the built-in store.
	URL string `json:"url"`
}

// StorageTestRequest is the body of POST /storage/settings/test: a
// candidate storage: block to try. It is a request type of its own, not
// StorageConfig, so the server's configuration struct never doubles as a
// wire type.
type StorageTestRequest struct {
	URL           string `json:"url"`
	Token         string `json:"token"`
	CredentialRef string `json:"credentialRef"`
}

// StorageTestResult reports whether a candidate storage configuration is
// actually reachable, without persisting it or restarting the server.
type StorageTestResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// StorageSettings returns the read-only storage configuration diagnostic —
// the configured storage block plus the store the server is running with.
// There is deliberately no corresponding "write"/"update" method: see
// StorageSettingsView's doc comment for why the backend-connection fields
// are no longer editable through this API.
func (p *App) StorageSettings() (StorageSettingsView, error) {
	cfg := p.cfg.Storage
	view := StorageSettingsView{
		Config: StorageConfigView{
			TokenSet:      cfg.Token != "",
			CredentialRef: cfg.CredentialRef,
		},
		Effective: EffectiveStoreView{
			Backend: p.Settings().ArtifactStore.Backend,
			URL:     redactStorageURL(p.storageURL),
		},
	}
	if cfg.URL != "" {
		view.Config.URL = redactStorageURL(cfg.URL)
	}
	return view, nil
}

// TestStorageSettings opens the given candidate configuration (without
// persisting it or touching the running server's own store) and attempts a
// bounded-timeout List to confirm the backend is actually reachable — as
// opposed to just well-formed. A misconfigured but "successfully opened"
// client (e.g. an S3 client pointed at an unreachable endpoint) only fails
// on first real use, which is exactly what this forces to happen now,
// bounded, instead of on some later unbounded request.
func (p *App) TestStorageSettings(ctx context.Context, cfg StorageTestRequest) StorageTestResult {
	rawURL := strings.TrimSpace(cfg.URL)
	if rawURL == "" {
		outputDir := p.cfg.OutputDir
		if outputDir == "" {
			outputDir = "./piper-outputs"
		}
		rawURL = "file://" + filepath.Join(outputDir, "store")
	}
	if cfg.CredentialRef != "" {
		injected, err := injectStorageCredential(ctx, p.credentials, rawURL, cfg.CredentialRef)
		if err != nil {
			return StorageTestResult{OK: false, Message: err.Error()}
		}
		rawURL = injected
	}

	testCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	st, err := storage.Open(rawURL, cfg.Token)
	if err != nil {
		return StorageTestResult{OK: false, Message: err.Error()}
	}
	if closer, ok := st.(interface{ Close() error }); ok {
		defer func() { _ = closer.Close() }()
	}
	if _, err := st.List(testCtx, "", ""); err != nil {
		return StorageTestResult{OK: false, Message: err.Error()}
	}
	return StorageTestResult{OK: true, Message: "connected"}
}

func (p *App) storageBackendName() string {
	switch p.store.(type) {
	case *storage.LocalStore:
		return "file"
	case *storage.HTTPStore:
		return "http"
	case *storage.S3Store:
		return "s3"
	default:
		return ""
	}
}
