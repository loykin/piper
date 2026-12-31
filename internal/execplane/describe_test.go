package execplane

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/rundelete"
	"github.com/loykin/piper/internal/settings"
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

// describe is the Member's answer through the Home: health and value by section
// title and label.
func describe(t *testing.T, p *App) (health map[string]settings.Health, values map[string]string, body string) {
	t.Helper()
	rec := serveSystem(p.Handler(nil), http.MethodGet, "/api/system/federation/members/"+project.LocalMemberID+"/settings", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET settings = %d: %s", rec.Code, rec.Body.String())
	}
	var sheet settings.Sheet
	if err := json.Unmarshal(rec.Body.Bytes(), &sheet); err != nil {
		t.Fatal(err)
	}
	health, values = map[string]settings.Health{}, map[string]string{}
	for _, section := range sheet.Sections {
		if section.Health != nil {
			health[section.Title] = *section.Health
		}
		for _, item := range section.Items {
			values[section.Title+"/"+item.Label] = string(item.Value)
		}
	}
	return health, values, rec.Body.String()
}

func TestDescribeBuiltIn(t *testing.T) {
	outputDir := t.TempDir()
	p := newTestPiper(t, Config{OutputDir: outputDir})
	health, values, _ := describe(t, p)
	for _, title := range []string{settings.ArtifactStore, settings.Metrics, settings.Database, settings.OldData} {
		if health[title] != (settings.Health{State: settings.Healthy}) {
			t.Errorf("%s = %+v, want healthy", title, health[title])
		}
	}
	for label, want := range map[string]string{
		"Artifact Store/Folder":                    filepath.Join(outputDir, "store"),
		"Metrics/Kept In":                          "SQLite, in the database",
		"Database/Kind":                            "SQLite",
		"Database/Space of Deleted Rows":           "Returned to the disk after each pass",
		"Old Data/Projects With Their Own Periods": "0",
	} {
		if values[label] != want {
			t.Errorf("%s = %q, want %q", label, values[label], want)
		}
	}
	if values["Database/Size"] == "" || values["Artifact Store/Free on Disk"] == "" {
		t.Errorf("no sizes: %v", values)
	}
	p.retention.Run(t.Context())
	days := 3
	if err := p.runDeleter.Set(t.Context(), project.DefaultID, rundelete.Setting{RunDays: &days}); err != nil {
		t.Fatal(err)
	}
	if _, values, _ = describe(t, p); values["Old Data/Deleted Then"] != "Nothing was due" || values["Old Data/Projects With Their Own Periods"] != "1" {
		t.Errorf("after a pass: %v", values)
	}
}

// What was configured comes first, in the same section as what the part says.
func TestDescribeJoinsTheConfigFile(t *testing.T) {
	var file settings.Sheet
	file.Add(settings.ArtifactStore, settings.Text("Store", "Built in"))
	file.Add("Notebooks", settings.Text("Ports", "1-2"))
	p := newTestPiper(t, Config{OutputDir: t.TempDir(), Settings: file})
	for range 2 { // asking changes nothing
		sheet := p.Describe(t.Context())
		if len(sheet.Sections) != 5 || sheet.Sections[0].Items[0].Label != "Store" || sheet.Sections[0].Items[1].Label != "Kind" {
			t.Fatalf("sheet = %+v", sheet)
		}
	}
}

func TestDescribeBrokenS3IsUnreachable(t *testing.T) {
	const accessKey, secretKey = "AKIAABCDEFGHIJKLMNOP", "s3-secret-value"
	broken := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>AccessDenied</Code>` +
			`<Message>denied for ` + accessKey + ` / ` + secretKey + `</Message></Error>`))
	}
	p := newTestPiper(t, Config{OutputDir: t.TempDir(), Storage: StorageConfig{URL: fakeS3URL(t, broken, accessKey, secretKey)}})
	health, values, body := describe(t, p)
	if h := health[settings.ArtifactStore]; h.State != settings.Unreachable || h.Message == "" {
		t.Fatalf("store = %+v, want unreachable with a message", h)
	}
	if v := values["Artifact Store/Versioning"]; !strings.Contains(v, "s3:GetBucketVersioning") {
		t.Errorf("versioning = %q, want the missing right", v)
	}
	for _, secret := range []string{accessKey, secretKey} {
		if strings.Contains(body, secret) {
			t.Fatalf("settings leak %q: %s", secret, body)
		}
	}
}

func TestDescribeDegradedMetrics(t *testing.T) {
	p := newTestPiper(t, Config{
		OutputDir: t.TempDir(),
		Stats: StatsConfig{
			Spool:   StatsSpoolConfig{MaxBytes: 1 << 20},
			Metrics: StatsBackendConfig{URL: "elasticsearch://unreachable.invalid/piper", CredentialRef: "missing-cred"},
		},
	})
	health, _, _ := describe(t, p)
	if h := health[settings.Metrics]; h.State != settings.Degraded || h.Message == "" {
		t.Fatalf("metrics = %+v, want degraded with a message", h)
	}
}

func TestDescribeHidesSecrets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "url-password bearer-secret", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	p := newTestPiper(t, Config{
		OutputDir: t.TempDir(),
		Storage:   StorageConfig{URL: "http://ops:url-password@" + host + "/piper", Token: "bearer-secret"},
	})
	health, values, body := describe(t, p)
	for _, secret := range []string{"url-password", "bearer-secret"} {
		if strings.Contains(body, secret) {
			t.Fatalf("settings leak %q: %s", secret, body)
		}
	}
	if values["Artifact Store/Address"] != "http://ops@"+host+"/piper" || health[settings.ArtifactStore].State != settings.Unreachable {
		t.Fatalf("store = %v, %+v", values, health)
	}
}
