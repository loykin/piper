package execplane

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

// Project pages read the owning Member's settings through the project
// router, as a viewer: the MLflow pages say export is off from
// integrations.mlflow.enabled, and forms default from the runtime.
func TestProjectSystemSettingsReportTheMember(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		cfg := Config{OutputDir: t.TempDir()}
		cfg.Integrations.Mlflow.Enabled = enabled
		p := newTestPiper(t, cfg)
		const projectID = "settings-project"
		if err := p.seedProject(context.Background(), projectID); err != nil {
			t.Fatal(err)
		}
		rec := serveSystem(p.Handler(nil), http.MethodGet, "/api/projects/"+projectID+"/system-settings", "")
		var got SystemSettings
		if err := json.Unmarshal(rec.Body.Bytes(), &got); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("GET system-settings = %d: %s (%v)", rec.Code, rec.Body.String(), err)
		}
		if got.Integrations.Mlflow.Enabled != enabled {
			t.Fatalf("integrations.mlflow.enabled = %v, want the config's %v", got.Integrations.Mlflow.Enabled, enabled)
		}
		if want := p.Settings().Runtime.Type; got.Runtime.Type != want {
			t.Fatalf("runtime.type = %q, want %q", got.Runtime.Type, want)
		}
	}
}
