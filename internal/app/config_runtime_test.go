package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/loykin/piper/internal/runlifecycle"
	"github.com/loykin/piper/pkg/credential"
	"github.com/loykin/piper/pkg/integration/mlflow"
	"github.com/loykin/piper/pkg/project"
)

func TestConfigValidateK8sRuntime(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Server.AllowInsecureDevKey = true
	cfg.Storage.URL = "s3://bucket"
	cfg.Server.WorkloadKey = "test-workload-key"
	cfg.Runtime = RuntimeConfig{Type: RuntimeK8s, WorkloadURL: "http://piper:8080", K8s: K8sRuntimeConfig{
		Client: fake.NewSimpleClientset(), Namespaces: []string{"runs"},
	}}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestConfigValidateRejectsInvalidMLflowCIDR(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Storage.URL = "s3://bucket"
	cfg.Runtime = RuntimeConfig{Type: RuntimeBaremetal}
	cfg.Integrations.Mlflow.AllowedCIDRs = []string{"invalid"}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "allowed_cidrs") {
		t.Fatalf("Validate() error = %v, want allowed_cidrs error", err)
	}
}

func TestPiperPreventsDeletingMLflowCredentialInUse(t *testing.T) {
	cfg := DefaultConfig()
	cfg.OutputDir = t.TempDir()
	cfg.Server.AllowInsecureDevKey = true
	cfg.Storage.URL = "s3://bucket"
	cfg.Auth.Trusted = true
	cfg.Runtime = RuntimeConfig{Type: RuntimeBaremetal}
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	ctx := context.Background()
	if _, err := p.credentials.Create(ctx, project.DefaultID, credential.CreateRequest{
		Name: "mlflow-cred", Kind: credential.KindMlflow,
		Data: map[string]string{"token": "secret"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := p.repos.Mlflow.CreateIntegration(ctx, &mlflow.MLflowIntegration{
		ID: "ml-1", ProjectID: project.DefaultID, Name: "tracking",
		TrackingURI: "https://mlflow.example.com", CredentialRef: "mlflow-cred",
		Enabled: true, Default: true, ExportPipelines: true,
		ArtifactMode: string(mlflow.ArtifactModeReference),
	}); err != nil {
		t.Fatal(err)
	}
	if err := p.credentials.Delete(ctx, project.DefaultID, "mlflow-cred"); !errors.Is(err, credential.ErrInUse) {
		t.Fatalf("Delete() error = %v, want ErrInUse", err)
	}
}

func TestSettingsExposeServerOwnedRuntime(t *testing.T) {
	p := &App{cfg: Config{
		Runtime: RuntimeConfig{Type: RuntimeK8s, K8s: K8sRuntimeConfig{Namespaces: []string{"piper", "team-a"}}},
		Storage: StorageConfig{URL: "s3://bucket"},
	}}
	got := p.Settings().Runtime
	if got.Type != RuntimeK8s {
		t.Fatalf("Settings().Runtime.Type = %q, want %q", got.Type, RuntimeK8s)
	}
	// The k8s notebook form defaults its namespace to the first allowed one.
	if !slices.Equal(got.Namespaces, []string{"piper", "team-a"}) {
		t.Fatalf("Settings().Runtime.Namespaces = %v, want runtime.namespaces", got.Namespaces)
	}
}

// runtime.workload_url and server.workload_key are required for docker and
// k8s whatever the storage backend: workloads reach every backend through
// /store with a project token.
func TestConfigValidateWorkloadRuntimesRequireWorkloadURLAndKey(t *testing.T) {
	for _, runtime := range []RuntimeConfig{
		{Type: RuntimeK8s, K8s: K8sRuntimeConfig{Client: fake.NewSimpleClientset(), Namespaces: []string{"runs"}}},
		{Type: RuntimeDocker},
	} {
		cfg := DefaultConfig()
		cfg.Server.AllowInsecureDevKey = true
		cfg.Storage.URL = "s3://bucket"
		cfg.Server.WorkloadKey = "test-workload-key"
		cfg.Runtime = runtime
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "runtime.workload_url is required") {
			t.Fatalf("%s: Validate() error = %v, want workload_url requirement", runtime.Type, err)
		}
		cfg.Runtime.WorkloadURL = "http://piper:8080"
		cfg.Server.WorkloadKey = ""
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "server.workload_key is required") {
			t.Fatalf("%s: Validate() error = %v, want workload_key requirement", runtime.Type, err)
		}
	}
}

// TestNewDefaultsK8sJobTTLAfterFinished covers an adversarial QA
// finding (2026-08-31): runtime.k8s.ttl_after_finished left
// unset used to mean "never auto-delete finished Jobs" (nil is also
// k8slauncher.Launcher.buildJob's own no-TTL sentinel), so completed Jobs
// piled up in the cluster forever by default. New() now defaults it to 24h
// when nil, while an operator's explicit 0 (opt out of auto-cleanup) is
// still honored as-is.
func TestNewDefaultsK8sJobTTLAfterFinished(t *testing.T) {
	client := fake.NewSimpleClientset()
	cfg := DefaultConfig()
	cfg.OutputDir = t.TempDir()
	cfg.Server.AllowInsecureDevKey = true
	cfg.Storage.URL = "s3://bucket"
	cfg.Server.WorkloadKey = "test-workload-key"
	cfg.Runtime = RuntimeConfig{Type: RuntimeK8s, WorkloadURL: "http://piper:8080", K8s: K8sRuntimeConfig{
		Client: client, Namespaces: []string{"runs"}, PipelineRunnerImage: "piper:test",
	}}
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()

	if p.cfg.Runtime.K8s.TTLAfterFinished == nil {
		t.Fatal("TTLAfterFinished is nil after New(), want defaulted")
	}
	if got, want := *p.cfg.Runtime.K8s.TTLAfterFinished, defaultK8sJobTTLAfterFinishedSeconds; got != want {
		t.Fatalf("TTLAfterFinished = %d, want default %d", got, want)
	}

	ctx := project.WithContext(context.Background(), project.Context{ID: project.DefaultID})
	yaml := `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: ttl-default-check
spec:
  steps:
    - name: run
      driver:
        placement:
          runtime: k8s
        k8s:
          image: alpine:3.20
          namespace: runs
      run:
        command: [sh, -c, echo ok]
`
	if _, err := p.runs.StartRunFromAPI(ctx, runlifecycle.RunRequest{YAML: yaml}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		jobs, listErr := client.BatchV1().Jobs("runs").List(ctx, metav1.ListOptions{})
		if listErr != nil {
			t.Fatal(listErr)
		}
		if len(jobs.Items) == 1 {
			if jobs.Items[0].Spec.TTLSecondsAfterFinished == nil {
				t.Fatal("created Job has no TTLSecondsAfterFinished set")
			}
			if got, want := *jobs.Items[0].Spec.TTLSecondsAfterFinished, defaultK8sJobTTLAfterFinishedSeconds; got != want {
				t.Fatalf("Job TTLSecondsAfterFinished = %d, want %d", got, want)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("direct runtime did not create a Job")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestPiperK8sRuntimeDispatchesWithoutRegisteredPipelineWorker(t *testing.T) {
	client := fake.NewSimpleClientset()
	cfg := DefaultConfig()
	cfg.OutputDir = t.TempDir()
	cfg.Server.AllowInsecureDevKey = true
	cfg.Storage.URL = "s3://bucket"
	cfg.Server.WorkloadKey = "test-workload-key"
	cfg.Runtime = RuntimeConfig{Type: RuntimeK8s, WorkloadURL: "http://piper:8080", K8s: K8sRuntimeConfig{
		Client: client, Namespaces: []string{"runs"}, PipelineRunnerImage: "piper:test",
	}}
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()

	yaml := `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: direct-k8s
spec:
  steps:
    - name: run
      driver:
        placement:
          runtime: k8s
        k8s:
          image: alpine:3.20
          namespace: runs
      run:
        command: [sh, -c, echo ok]
`
	ctx := project.WithContext(context.Background(), project.Context{ID: project.DefaultID})
	runID, err := p.runs.StartRunFromAPI(ctx, runlifecycle.RunRequest{YAML: yaml})
	if err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		jobs, listErr := client.BatchV1().Jobs("runs").List(ctx, metav1.ListOptions{})
		if listErr != nil {
			t.Fatal(listErr)
		}
		if len(jobs.Items) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("direct runtime did not create a Job for run %s", runID)
		}
		time.Sleep(20 * time.Millisecond)
	}

	if err := p.queue.Cancel(ctx, project.DefaultID, runID); err != nil {
		t.Fatal(err)
	}
	jobs, err := client.BatchV1().Jobs("runs").List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs.Items) != 0 {
		t.Fatalf("jobs after queue cancellation = %d, want 0", len(jobs.Items))
	}
}
