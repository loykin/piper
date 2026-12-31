//go:build !windows

package execplane

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/serving"
)

// Bare-metal services end with the host or the container Piper runs in. The next
// start brings back the ones nobody stopped, and says of one it cannot why.
func TestLostServicesAreRestartedOnStartup(t *testing.T) {
	const projectID = "proj-lost"
	cfg := Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{
		Type: RuntimeBaremetal, Baremetal: BaremetalRuntimeConfig{Concurrency: 2, MetaDir: t.TempDir()},
	}}
	ctx := security.WithIdentity(context.Background(), &security.Identity{ID: "dana"})
	p := newTestPiper(t, cfg)
	if err := p.seedProject(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	router := p.Handler(nil)
	await := func(p *App, name, status string) *serving.Service {
		t.Helper()
		var svc *serving.Service
		for range 750 {
			var err error
			if svc, err = p.repos.Serving.Get(ctx, projectID, name); err != nil {
				t.Fatal(err)
			}
			if svc != nil && svc.Status == status {
				return svc
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%s = %+v, want %s", name, svc, status)
		return nil
	}
	for _, name := range []string{"web", "gone", "off"} {
		createTestUpload(t, router, projectID, "model-"+name, uploadFilePart{"m.txt", name})
		if _, err := p.DeployService(ctx, projectID, []byte(`apiVersion: piper/v1
kind: ModelService
metadata: {name: `+name+`}
spec:
  model: {from_upload: model-`+name+`}
  run:
    command: ["sh", "-c", "exec python3 -m http.server $PIPER_SERVICE_PORT --directory $PIPER_MODEL_DIR"]
    health_path: /
`)); err != nil {
			t.Fatal(err)
		}
		await(p, name, serving.StatusRunning)
	}
	if err := p.StopService(ctx, projectID, "off"); err != nil {
		t.Fatal(err)
	}
	await(p, "off", serving.StatusStopped)

	// Piper ends first, then its services. The old engine still sees the exits here,
	// which it could not when all end at once, so what it cleans up is put back.
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	dir := servingProcessDir(cfg.OutputDir)
	for _, name := range []string{"web", "gone"} {
		meta := filepath.Join(dir, projectID+"__"+name+".meta.json")
		kept, err := os.ReadFile(meta)
		if err != nil {
			t.Fatal(err)
		}
		pidFile, err := os.ReadFile(filepath.Join(dir, projectID+"__"+name+".pid"))
		if err != nil {
			t.Fatal(err)
		}
		pid, err := strconv.Atoi(strings.SplitN(string(pidFile), "\n", 2)[0])
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		for range 500 {
			if _, err := os.Stat(meta); os.IsNotExist(err) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err := os.WriteFile(meta, kept, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	uploads, err := filepath.Glob(filepath.Join(cfg.OutputDir, "store", "projects", projectID, "uploads", "model-gone*"))
	if err != nil || len(uploads) == 0 {
		t.Fatalf("stored model = %v, %v", uploads, err)
	}
	for _, folder := range uploads {
		if err := os.RemoveAll(folder); err != nil {
			t.Fatal(err)
		}
	}

	next := newTestPiper(t, cfg)
	t.Cleanup(func() { _ = next.StopService(ctx, projectID, "web") })
	svc := await(next, "web", serving.StatusRunning)
	if svc.CreatedBy != "dana" || svc.Reason != "" {
		t.Errorf("web = %+v, want dana's deployment without a reason", svc)
	}
	resp, err := http.Get(svc.Endpoint + "/m.txt")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("model through the service = %d", resp.StatusCode)
	}
	ended, err := next.repos.Serving.ListHistory(ctx, projectID, listing.Query{Search: "web", Limit: 10})
	if err != nil || len(ended.Items) != 1 || ended.Items[0].Status != serving.StatusStopped || ended.Items[0].Reason != history.ReasonLost {
		t.Errorf("history = %+v, %v; want the lost deployment", ended, err)
	}
	if svc := await(next, "gone", serving.StatusFailed); !strings.Contains(svc.Reason, "could not be started again") {
		t.Errorf("gone = %+v, want why it could not start", svc)
	}
	if svc := await(next, "off", serving.StatusStopped); svc.IsLost() {
		t.Errorf("off = %+v, which its user stopped", svc)
	}
}
