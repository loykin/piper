package execplane

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/loykin/piper/internal/alerting"
	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/outbound"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/store"
)

// A run that startup recovery ends failed alerts like any other failed run:
// the alerting engine is subscribed before recovery runs.
func TestStartupRecoveryFailureAlerts(t *testing.T) {
	received := make(chan string, 4)
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var body struct {
			Fields struct {
				Event map[string]any `json:"event"`
			} `json:"fields"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		id, _ := body.Fields.Event["run_id"].(string)
		received <- id
	}))
	defer hook.Close()

	dir := t.TempDir()
	cfg := Config{
		OutputDir: dir,
		DB:        store.DBConfig{Path: filepath.Join(dir, "execution.db")},
		Outbound:  outbound.Policy{AllowHTTP: true, TrustedCIDRs: []string{"127.0.0.0/8"}},
	}
	before := newTestMember(t, cfg)
	ctx := t.Context()
	if err := before.repos.Project.Create(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	if _, err := before.credentials.Create(ctx, "p", credential.CreateRequest{Name: "ops", Kind: credential.KindWebhook, Data: map[string]string{"url": hook.URL}}); err != nil {
		t.Fatal(err)
	}
	rule := &alerting.Rule{ID: "r", ProjectID: "p", Name: "failures", Source: alerting.SourceEvent, EventType: "run.completed", When: `fields.status == "failed"`, Notify: []string{"ops"}, NotifyJSON: `["ops"]`, Enabled: true}
	if err := before.repos.AlertRule.Create(ctx, rule); err != nil {
		t.Fatal(err)
	}
	if err := before.repos.Run.Create(ctx, &run.Run{ID: "interrupted", ProjectID: "p", PipelineName: "x", Status: run.StatusRunning, StartedAt: time.Now().UTC(), PipelineYAML: "spec: [", ParamsJSON: "{}"}); err != nil {
		t.Fatal(err)
	}
	if err := before.Close(); err != nil {
		t.Fatal(err)
	}

	newTestMember(t, cfg)
	select {
	case id := <-received:
		if id != "interrupted" {
			t.Fatalf("alerted for run %q", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no alert for a run that startup recovery failed")
	}
}
