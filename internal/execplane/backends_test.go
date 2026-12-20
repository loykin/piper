package execplane

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/project"
)

// healthyS3 answers every request with an empty bucket listing.
func healthyS3(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/xml")
	_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>` +
		`<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">` +
		`<Name>bucket</Name><Prefix>projects/</Prefix><KeyCount>0</KeyCount>` +
		`<MaxKeys>1000</MaxKeys><IsTruncated>false</IsTruncated></ListBucketResult>`))
}

// fakeS3URL starts an S3 endpoint served by handler and returns a storage
// URL for a bucket on it with the given static keys.
func fakeS3URL(t *testing.T, handler http.HandlerFunc, accessKey, secretKey string) string {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	q := url.Values{
		"endpoint": {srv.URL}, "s3ForcePathStyle": {"true"}, "region": {"us-east-1"},
		"accessKey": {accessKey}, "secretKey": {secretKey},
	}
	return "s3://bucket?" + q.Encode()
}

func getMemberBackends(t *testing.T, p *App) (MemberBackends, string) {
	t.Helper()
	rec := serveSystem(p.Handler(nil), http.MethodGet, "/api/system/federation/members/"+project.LocalMemberID+"/backends", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET backends = %d: %s", rec.Code, rec.Body.String())
	}
	var out MemberBackends
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out, rec.Body.String()
}

func TestMemberBackendsBuiltInStoreIsHealthy(t *testing.T) {
	outputDir := t.TempDir()
	p := newTestPiper(t, Config{OutputDir: outputDir})
	out, _ := getMemberBackends(t, p)

	store := out.ArtifactStore
	if store.Backend != "file" || !store.BuiltIn || store.TokenSet || store.CredentialRef != "" {
		t.Fatalf("artifact_store = %+v, want the built-in file store", store)
	}
	if want := "file://" + filepath.Join(outputDir, "store"); store.URL != want {
		t.Fatalf("artifact_store.url = %q, want %q", store.URL, want)
	}
	if store.Health != (BackendHealth{State: BackendHealthy}) {
		t.Fatalf("artifact_store.health = %+v, want healthy", store.Health)
	}
	if out.Stats.LogsBackend != "database" || out.Stats.MetricsBackend != "database" || out.Stats.Health.State != BackendHealthy {
		t.Fatalf("stats = %+v, want the healthy database backends", out.Stats)
	}
}

func TestMemberBackendsBrokenS3IsUnreachable(t *testing.T) {
	const accessKey, secretKey = "AKIAABCDEFGHIJKLMNOP", "s3-secret-value"
	broken := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>AccessDenied</Code>` +
			`<Message>denied for ` + accessKey + ` / ` + secretKey + `</Message></Error>`))
	}
	p := newTestPiper(t, Config{OutputDir: t.TempDir(), Storage: StorageConfig{URL: fakeS3URL(t, broken, accessKey, secretKey)}})
	out, body := getMemberBackends(t, p)

	store := out.ArtifactStore
	if store.Backend != "s3" || store.BuiltIn {
		t.Fatalf("artifact_store = %+v, want a configured s3 store", store)
	}
	if store.Health.State != BackendUnreachable || store.Health.Message == "" {
		t.Fatalf("artifact_store.health = %+v, want unreachable with a message", store.Health)
	}
	for _, secret := range []string{accessKey, secretKey} {
		if strings.Contains(body, secret) {
			t.Fatalf("backends leak %q: %s", secret, body)
		}
	}
}

func TestMemberBackendsDegradedStatsIsDegraded(t *testing.T) {
	p := newTestPiper(t, Config{
		OutputDir: t.TempDir(),
		Stats: StatsConfig{
			Spool: StatsSpoolConfig{MaxBytes: 1 << 20},
			Logs:  StatsBackendConfig{URL: "elasticsearch://unreachable.invalid/piper", CredentialRef: "missing-cred"},
		},
	})
	out, _ := getMemberBackends(t, p)
	if out.Stats.Health.State != BackendDegraded || out.Stats.Health.Message == "" {
		t.Fatalf("stats.health = %+v, want degraded with a message", out.Stats.Health)
	}

	// The Log Viewer's project route reports the same status.
	const projectID = "stats-project"
	if err := p.seedProject(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
	rec := serveSystem(p.Handler(nil), http.MethodGet, "/api/projects/"+projectID+"/stats/capabilities", "")
	var stats StatsStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("GET stats/capabilities = %d: %s (%v)", rec.Code, rec.Body.String(), err)
	}
	if stats != out.Stats {
		t.Fatalf("stats/capabilities = %+v, want the backends' stats %+v", stats, out.Stats)
	}
}

func TestMemberBackendsHideSecrets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "url-password bearer-secret", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	p := newTestPiper(t, Config{
		OutputDir: t.TempDir(),
		Storage:   StorageConfig{URL: "http://ops:url-password@" + host + "/piper", Token: "bearer-secret"},
	})
	out, body := getMemberBackends(t, p)
	for _, secret := range []string{"url-password", "bearer-secret"} {
		if strings.Contains(body, secret) {
			t.Fatalf("backends leak %q: %s", secret, body)
		}
	}
	store := out.ArtifactStore
	if want := "http://ops:%2A%2A%2A@" + host + "/piper"; store.URL != want {
		t.Fatalf("artifact_store.url = %q, want %q", store.URL, want)
	}
	if !store.TokenSet || store.Backend != "http" || store.Health.State != BackendUnreachable {
		t.Fatalf("artifact_store = %+v, want token_set, http, unreachable", store)
	}
}
