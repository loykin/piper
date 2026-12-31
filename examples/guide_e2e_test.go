//go:build example_e2e

package examples

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	piper "github.com/loykin/piper"
	"github.com/loykin/piper/cmd/piper/config"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/testutil"
)

func guideFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(moduleRoot(t), "examples", "guide", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Every manifest shown in docs/guide is a part of a file in examples/guide,
// and the server accepts each of those files.
func TestGuideShowsTheExamples(t *testing.T) {
	root := moduleRoot(t)
	files, _ := filepath.Glob(filepath.Join(root, "examples", "guide", "*"))
	var examples []string
	for _, f := range files {
		text := guideFile(t, filepath.Base(f))
		examples = append(examples, text)
		var err error
		switch {
		case strings.HasSuffix(f, ".json"):
			err = json.Unmarshal([]byte(text), &map[string]any{})
		case strings.Contains(text, "kind: Pipeline\n"):
			_, err = pipeline.Parse([]byte(text))
		case strings.Contains(text, "kind: Notebook\n"):
			_, err = notebook.Parse([]byte(text))
		case strings.HasPrefix(text, "version: "):
			loader := config.NewLoader()
			loader.SetConfigFile(f)
			var cfg config.RootConfig
			if cfg, err = loader.Load(); err == nil {
				err = config.ValidateServer(cfg)
			}
		default:
			_, err = serving.Parse([]byte(text))
		}
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(f), err)
		}
	}
	pages, _ := filepath.Glob(filepath.Join(root, "docs", "guide", "*.md"))
	shown := 0
	for _, page := range pages {
		data, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		for i, part := range strings.Split(string(data), "```") {
			language, block, _ := strings.Cut(part, "\n")
			if i%2 == 0 || (language != "yaml" && language != "json") {
				continue
			}
			shown++
			if !strings.Contains(strings.Join(examples, "\n"), block) {
				t.Errorf("%s shows what no file in examples/guide has:\n%s", filepath.Base(page), block)
			}
			if language == "json" && !json.Valid([]byte(block)) {
				t.Errorf("%s shows a request body that is not JSON:\n%s", filepath.Base(page), block)
			}
		}
	}
	if len(examples) == 0 || shown == 0 {
		t.Fatalf("%d example files, %d blocks", len(examples), shown)
	}
}

// guideServer is a bare-metal Piper that may call a receiver on this host.
func guideServer(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	port := testutil.FreePort(t)
	p, err := piper.New(piper.Config{
		OutputDir: filepath.Join(dir, "outputs"),
		Auth:      piper.AuthConfig{Trusted: true},
		Server:    piper.ServerConfig{Addr: fmt.Sprintf("127.0.0.1:%d", port), AllowInsecureDevKey: true},
		Outbound:  piper.OutboundPolicy{AllowHTTP: true, TrustedHosts: []string{"127.0.0.1"}},
		Runtime: piper.RuntimeConfig{
			WorkloadAddr: fmt.Sprintf("127.0.0.1:%d", testutil.FreePort(t)),
			Type:         piper.RuntimeBaremetal,
			Baremetal:    piper.BaremetalRuntimeConfig{MetaDir: filepath.Join(dir, "meta")},
		},
		Notebook: piper.NotebookRuntimeConfig{NotebooksRoot: filepath.Join(dir, "notebooks")},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan struct{})
	go func() { defer close(served); _ = p.Serve(ctx, piper.ServeOption{}) }()
	t.Cleanup(func() { cancel(); <-served; _ = p.Close() })
	url := fmt.Sprintf("http://127.0.0.1:%d", port)
	waitReady(t, defaultProjectAPI(url)+"/runs", 10*time.Second)
	return url
}

// guideCall sends body as JSON and returns the answer; a status of 300 or more
// fails the test.
func guideCall(t *testing.T, method, url string, body any) string {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, url, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		t.Fatalf("%s %s = %d: %s", method, url, resp.StatusCode, answer)
	}
	return string(answer)
}

// docs/guide/tables.md: every file of the example is read as the page draws it.
func TestGuideTables(t *testing.T) {
	url := guideServer(t)
	id := submitPipeline(t, url, guideFile(t, "tables.yaml"))
	if status := pollRunStatus(t, url, id, 60*time.Second); status != "success" {
		t.Fatalf("status = %s, log:\n%s", status, fetchStepLogs(t, url, id, "check"))
	}
	for file, want := range map[string]string{
		"by_kind.csv": `{"name":"kind","type":"text"},{"name":"result","type":"text"},{"name":"count","type":"number"}`,
		"by_day.csv":  `{"name":"day","type":"time"},{"name":"found","type":"number"}`,
		"scores.csv":  `{"name":"score","type":"number"}`,
	} {
		if got := guideCall(t, http.MethodGet, defaultProjectAPI(url)+"/runs/"+id+"/tables/check/report/"+file, nil); !strings.Contains(got, want) {
			t.Errorf("%s = %.300s", file, got)
		}
	}
}

// docs/guide/prepare.md, a step. Its prepare installs from the package index.
func TestGuidePrepareStep(t *testing.T) {
	url := guideServer(t)
	id := submitPipeline(t, url, guideFile(t, "prepare.yaml"))
	status := pollRunStatus(t, url, id, 90*time.Second)
	if logs := fetchStepLogs(t, url, id, "train"); status != "success" || !strings.Contains(logs, "ready 6") {
		t.Fatalf("status = %s, log:\n%s", status, logs)
	}

	broken := strings.Replace(guideFile(t, "prepare.yaml"), `"pyyaml"]`, `"--no-such-option"]`, 1)
	id = submitPipeline(t, url, broken)
	if status := pollRunStatus(t, url, id, 90*time.Second); status != "failed" {
		t.Fatalf("status with a failing prepare = %s", status)
	}
	if run := guideCall(t, http.MethodGet, defaultProjectAPI(url)+"/runs/"+id, nil); !strings.Contains(run, "prepare[1] failed") {
		t.Fatalf("the run does not say which prepare failed: %s", run)
	}
}

// docs/guide/prepare.md, a step that reuses what an earlier run prepared.
func TestGuideReusePrepare(t *testing.T) {
	url := guideServer(t)
	for i, skipped := range []bool{false, true} {
		id := submitPipeline(t, url, guideFile(t, "prepare-reuse.yaml"))
		status := pollRunStatus(t, url, id, 90*time.Second)
		logs := fetchStepLogs(t, url, id, "train")
		if status != "success" || !strings.Contains(logs, "6.0.3") || strings.Contains(logs, "prepare skipped") != skipped {
			t.Fatalf("run %d: status = %s, log:\n%s", i+1, status, logs)
		}
	}
}

// docs/guide/prepare.md, a notebook. JupyterLab comes from the package index.
func TestGuidePrepareNotebook(t *testing.T) {
	url := guideServer(t)
	api := defaultProjectAPI(url)
	guideCall(t, http.MethodPost, api+"/notebooks", map[string]string{"yaml": guideFile(t, "prepare-notebook.yaml")})
	t.Cleanup(func() {
		req, _ := http.NewRequest(http.MethodDelete, api+"/notebooks/guide-notebook", nil)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	})
	if !pollNotebookStatus(t, api, "guide-notebook", "running", 3*time.Minute) {
		t.Fatalf("not running: %s", guideCall(t, http.MethodGet, api+"/notebooks/guide-notebook/logs", nil))
	}
	// The shell of the prepare command reads $PWD and $(uname), not Piper.
	file := guideCall(t, http.MethodGet, url+"/projects/default/notebooks/guide-notebook/proxy/api/contents/prepared.txt", nil)
	if !strings.Contains(file, "prepared in /") || strings.Contains(file, `on \n`) {
		t.Fatalf("prepared.txt = %s", file)
	}
}

// docs/guide/prepare.md, a service. What the model needs comes from the package index.
func TestGuidePrepareService(t *testing.T) {
	url := guideServer(t)
	api := defaultProjectAPI(url)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	_ = form.WriteField("name", "guide-prepare-model")
	for name, text := range map[string]string{
		"requirements.txt": "pyyaml\n",
		"serve.py": `import http.server, os, yaml
class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(("yaml " + yaml.__version__).encode())
http.server.HTTPServer(("127.0.0.1", int(os.environ["PIPER_SERVICE_PORT"])), Handler).serve_forever()
`,
	} {
		part, err := form.CreateFormFile("files", name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(part, text)
	}
	_ = form.Close()
	resp, err := http.Post(api+"/uploads", form.FormDataContentType(), &body)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		t.Fatalf("upload = %d", resp.StatusCode)
	}

	status := func(want string) string {
		t.Helper()
		for deadline := time.Now().Add(90 * time.Second); ; time.Sleep(300 * time.Millisecond) {
			got := guideCall(t, http.MethodGet, api+"/services/guide-prepare", nil)
			if strings.Contains(got, `"status":"`+want+`"`) {
				return got
			}
			if time.Now().After(deadline) {
				t.Fatalf("not %s: %s\n%s", want, got, guideCall(t, http.MethodGet, api+"/services/guide-prepare/logs", nil))
			}
		}
	}
	guideCall(t, http.MethodPost, api+"/services", map[string]string{"yaml": guideFile(t, "prepare-service.yaml")})
	t.Cleanup(func() {
		req, _ := http.NewRequest(http.MethodDelete, api+"/services/guide-prepare", nil)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	})
	status("running")
	if got := guideCall(t, http.MethodGet, url+"/projects/default/services/predict/guide-prepare/", nil); !strings.HasPrefix(got, "yaml 6") {
		t.Fatalf("the service answered %q", got)
	}

	broken := strings.Replace(guideFile(t, "prepare-service.yaml"), `"-r"`, `"--no-such-option"`, 1)
	guideCall(t, http.MethodPost, api+"/services?replace=true", map[string]string{"yaml": broken})
	if got := status("failed"); !strings.Contains(got, "no such option") {
		t.Fatalf("the reason is not pip's last line: %s", got)
	}
}

// docs/guide/secrets.md
func TestGuideSecrets(t *testing.T) {
	url := guideServer(t)
	const secret = "guide-s3cret-value"
	guideCall(t, http.MethodPost, defaultProjectAPI(url)+"/credentials", map[string]any{
		"name": "training-db", "kind": "generic", "data": map[string]string{"password": secret},
	})
	id := submitPipeline(t, url, guideFile(t, "secrets.yaml"))
	status := pollRunStatus(t, url, id, 30*time.Second)
	if logs := fetchStepLogs(t, url, id, "train"); status != "success" || !strings.Contains(logs, "password is [REDACTED]") || strings.Contains(logs, secret) {
		t.Fatalf("status = %s, log:\n%s", status, logs)
	}
}

// docs/guide/alerts.md
func TestGuideAlerts(t *testing.T) {
	url := guideServer(t)
	received := make(chan string, 10)
	receiver := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received <- r.URL.Path + " " + r.Header.Get("Authorization") + " " + string(body)
	}))
	defer receiver.Close()

	api := defaultProjectAPI(url)
	guideCall(t, http.MethodPost, api+"/credentials", map[string]any{"name": "team-slack", "kind": "slack", "data": map[string]string{"webhook_url": receiver.URL + "/slack"}})
	guideCall(t, http.MethodPost, api+"/credentials", map[string]any{"name": "ops-webhook", "kind": "webhook", "data": map[string]string{"url": receiver.URL + "/ops", "header_Authorization": "guide"}})
	for _, name := range []string{"alert-rule-event.json", "alert-rule-metric.json"} {
		guideCall(t, http.MethodPost, api+"/alert-rules", json.RawMessage(guideFile(t, name)))
	}

	id := submitPipeline(t, url, guideFile(t, "alerts.yaml"))
	want := map[string]string{
		"the pipeline's notify": `/slack  {"text":"Piper pipeline failed: guide-alerts\nguide-alerts failed: run ` + id + ` of project default"}`,
		"the event rule":        `/ops guide {"title":"Piper alert: failed runs"`,
		"the metric rule":       `/ops guide {"title":"Piper alert: low accuracy"`,
	}
	timeout := time.After(30 * time.Second)
	for len(want) > 0 {
		select {
		case message := <-received:
			found := false
			for name, start := range want {
				if strings.HasPrefix(message, start) {
					delete(want, name)
					found = true
				}
			}
			if !found {
				t.Fatalf("unexpected message: %s", message)
			}
		case <-timeout:
			t.Fatalf("nothing came for %v", want)
		}
	}
}
