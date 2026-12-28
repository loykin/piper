//go:build k8s_e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/serving/servingdriver"
	"gopkg.in/yaml.v3"
)

// TestK8sE2E_SingleStepJobReportsSuccess is a real Kubernetes smoke test for
// the direct-runtime path: server -> Job -> agent exec -> server report, with
// the server itself dispatching Jobs in-process (runtime.type: k8s) — there
// is no separate worker process or tunnel involved.
//
// Prerequisites:
//
//	make docker IMAGE=piper/piper:e2e
//	kind load docker-image piper/piper:e2e
//	go test -tags=k8s_e2e -run TestK8sE2E_SingleStepJobReportsSuccess -v ./test/e2e
//
// Set PIPER_K8S_E2E_IMAGE to use a different image tag.
//
// The tests in this file target a "kind" cluster specifically: Docker
// Desktop's built-in Kubernetes does not share the local `docker build` image
// store, so a locally built image is never visible to it and every test here
// fails with pods stuck unable to pull the image (deployment never becomes
// ready, port-forward then reports "connection refused"). Use `kind` (or push
// the image through a registry the target cluster can actually pull from).
//
// Running the whole file together (no -run filter) takes several minutes
// across all five TestK8sE2E_* tests, which exceeds `go test`'s default
// 10-minute timeout and aborts with "panic: test timed out" partway through —
// pass `-timeout 30m` (or run tests individually via -run) when running the
// full k8s_e2e suite.
func TestK8sE2E_SingleStepJobReportsSuccess(t *testing.T) {
	requireKubectlCluster(t)

	image := os.Getenv("PIPER_K8S_E2E_IMAGE")
	if image == "" {
		image = "piper/piper:e2e"
	}
	ns := fmt.Sprintf("piper-e2e-%d", time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	kubectl(t, "create", "namespace", ns)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), time.Minute)
		defer cleanupCancel()
		_, _ = kubectlContext(cleanupCtx, nil, "delete", "namespace", ns, "--ignore-not-found=true")
	})

	applyK8sE2EServerManifests(t, ns, image)
	waitK8sE2EDeployment(t, ns, "piper-server", 90*time.Second)
	kubectl(t, "-n", ns, "rollout", "status", "deployment/seaweedfs", "--timeout=60s")
	waitK8sE2ES3Setup(t, ns)

	localPort := freeK8sE2EPort(t)
	pfCtx, pfCancel := context.WithCancel(ctx)
	defer pfCancel()
	pf := exec.CommandContext(pfCtx, "kubectl", "-n", ns, "port-forward", "svc/piper-server", fmt.Sprintf("%d:8080", localPort))
	var pfOutput bytes.Buffer
	pf.Stdout = &pfOutput
	pf.Stderr = &pfOutput
	if err := pf.Start(); err != nil {
		t.Fatalf("start port-forward: %v", err)
	}
	t.Cleanup(func() {
		pfCancel()
		_ = pf.Wait()
	})

	serverURL := fmt.Sprintf("http://127.0.0.1:%d", localPort)
	waitK8sE2EHTTP(t, serverURL+"/health", 30*time.Second)
	k8sE2ECreateProject(t, serverURL)

	runID := k8sE2EPostRun(t, serverURL, fmt.Sprintf(`
apiVersion: piper/v1
kind: Pipeline
metadata:
  name: k8s-e2e-smoke
spec:
  defaults:
    driver:
      placement:
        runtime: k8s
      k8s:
        image: alpine:3.20
        namespace: %s
  steps:
    - name: smoke
      run:
        command: ["sh", "-c", "echo k8s-e2e-ok"]
`, ns))

	if !waitK8sE2ERunStatus(t, serverURL, runID, "success", 2*time.Minute) {
		dumpK8sE2EDebug(t, ns)
		t.Fatalf("run %s did not reach success", runID)
	}
}

// TestK8sE2E_ServerRestartDoesNotDuplicateMetrics is a real-cluster
// reproduction of an adversarial QA finding (2026-08-31): a
// piper-server restart used to re-observe every already-Succeeded Job in
// the namespace with no terminal-status check and re-report that stale success
// through the same `complete` closure (runtime_composition.go) that a live
// completion uses — which called persistTaskMetrics unconditionally, before
// Queue.Complete's own idempotency check, so a duplicate metric row (and a
// duplicate metric.recorded event, which a metric-based Alert Rule's webhook
// subscribes to) was inserted on every single restart, for every already-
// finished Job still present in the cluster.
//
// The fix (Queue.CompleteApplied, wired into the `complete` closure) gates
// persistTaskMetrics on whether Complete actually transitioned the step —
// this test runs a pipeline step to success, records the metric row count,
// restarts piper-server while the Succeeded Job is still there, and
// asserts the count is unchanged.
func TestK8sE2E_ServerRestartDoesNotDuplicateMetrics(t *testing.T) {
	requireKubectlCluster(t)

	image := os.Getenv("PIPER_K8S_E2E_IMAGE")
	if image == "" {
		image = "piper/piper:e2e"
	}
	ns := fmt.Sprintf("piper-e2e-%d", time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()

	kubectl(t, "create", "namespace", ns)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), time.Minute)
		defer cleanupCancel()
		_, _ = kubectlContext(cleanupCtx, nil, "delete", "namespace", ns, "--ignore-not-found=true")
	})

	applyK8sE2EServerManifests(t, ns, image)
	waitK8sE2EDeployment(t, ns, "piper-server", 90*time.Second)
	kubectl(t, "-n", ns, "rollout", "status", "deployment/seaweedfs", "--timeout=60s")
	waitK8sE2ES3Setup(t, ns)

	localPort := freeK8sE2EPort(t)
	pfCtx, pfCancel := context.WithCancel(ctx)
	defer pfCancel()
	pf := exec.CommandContext(pfCtx, "kubectl", "-n", ns, "port-forward", "svc/piper-server", fmt.Sprintf("%d:8080", localPort))
	pf.Stdout = os.Stderr
	pf.Stderr = os.Stderr
	if err := pf.Start(); err != nil {
		t.Fatalf("start port-forward: %v", err)
	}
	t.Cleanup(func() { pfCancel(); _ = pf.Wait() })

	serverURL := fmt.Sprintf("http://127.0.0.1:%d", localPort)
	waitK8sE2EHTTP(t, serverURL+"/health", 30*time.Second)
	k8sE2ECreateProject(t, serverURL)

	const stepName = "train"
	runID := k8sE2EPostRun(t, serverURL, fmt.Sprintf(`
apiVersion: piper/v1
kind: Pipeline
metadata:
  name: k8s-e2e-restart-metrics
spec:
  defaults:
    driver:
      placement:
        runtime: k8s
      k8s:
        image: alpine:3.20
        namespace: %s
  steps:
    - name: %s
      run:
        command: ["sh", "-c", "echo '{\"acc\":0.9}' > $PIPER_OUTPUT_DIR/.metrics.json"]
`, ns, stepName))

	if !waitK8sE2ERunStatus(t, serverURL, runID, "success", 2*time.Minute) {
		dumpK8sE2EDebug(t, ns)
		t.Fatalf("run %s did not reach success", runID)
	}

	countAccMetrics := func() int {
		resp, err := http.Get(serverURL + k8sE2EProjectBase() + "/runs/" + runID + "/metrics?step=" + stepName + "&key=acc") //nolint:noctx
		if err != nil {
			t.Fatalf("query metrics: %v", err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read metrics response: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("query metrics status=%d body=%s", resp.StatusCode, body)
		}
		var points []struct {
			Key   string  `json:"key"`
			Value float64 `json:"value"`
		}
		if err := json.Unmarshal(body, &points); err != nil {
			t.Fatalf("decode metrics response %s: %v", body, err)
		}
		return len(points)
	}

	before := countAccMetrics()
	if before != 1 {
		t.Fatalf("acc metric rows before restart = %d, want exactly 1: run did the step actually write .metrics.json?", before)
	}

	// Restart against the Job that is
	// already Succeeded and still present in the cluster — this is the
	// exact sequence AA's manual repro used ("reproduces 100% on every
	// piper-server restart").
	podUID := strings.TrimSpace(kubectl(t, "-n", ns, "get", "pods", "-l", "app=piper-server", "-o", "jsonpath={.items[0].metadata.uid}"))
	kubectl(t, "-n", ns, "rollout", "restart", "deployment/piper-server")

	// kubectl rollout status right after rollout restart can race the
	// Deployment controller observing the new generation and report the old
	// rollout as already "successfully rolled out" — poll for an actual new,
	// Ready pod UID instead of trusting a single rollout status call (same
	// UID-comparison approach TestK8sE2E_NotebookLifecycle uses for its
	// StatefulSet pod replacement check).
	newPodUID := ""
	newPodName := ""
	restartDeadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(restartDeadline) {
		out, err := kubectlContext(ctx, nil, "-n", ns, "get", "pods", "-l", "app=piper-server",
			"-o", "jsonpath={.items[0].metadata.uid}{\"\\t\"}{.items[0].metadata.name}{\"\\t\"}{.items[0].status.containerStatuses[0].ready}")
		if err == nil {
			parts := strings.Split(strings.TrimSpace(out), "\t")
			if len(parts) == 3 && parts[0] != podUID && parts[2] == "true" {
				newPodUID, newPodName = parts[0], parts[1]
				break
			}
		}
		time.Sleep(time.Second)
	}
	if newPodUID == "" {
		dumpK8sE2EDebug(t, ns)
		t.Fatalf("piper-server pod did not restart to a new Ready pod within %s (still %s)", 2*time.Minute, podUID)
	}
	kubectl(t, "-n", ns, "wait", "pod/"+newPodName, "--for=condition=Ready", "--timeout=60s")

	// kubectl port-forward svc/X binds to whichever pod backed the service
	// at the moment it started; a rollout restart replaces that pod out from
	// under the tunnel, so it must be torn down and re-established against
	// the new pod before polling health again (same as
	// TestK8sE2E_NotebookLifecycle's server-restart step).
	pfCancel()
	_ = pf.Wait()
	pfCtx, pfCancel = context.WithCancel(ctx)
	pf = exec.CommandContext(pfCtx, "kubectl", "-n", ns, "port-forward", "svc/piper-server", fmt.Sprintf("%d:8080", localPort))
	pf.Stdout = os.Stderr
	pf.Stderr = os.Stderr
	if err := pf.Start(); err != nil {
		t.Fatalf("restart port-forward: %v", err)
	}
	t.Cleanup(func() { pfCancel(); _ = pf.Wait() })
	waitK8sE2EHTTP(t, serverURL+"/health", 30*time.Second)

	// Give the driver's 10s reconcile loop a few passes against the
	// still-Succeeded Job.
	time.Sleep(35 * time.Second)

	after := countAccMetrics()
	if after != before {
		dumpK8sE2EDebug(t, ns)
		t.Fatalf("acc metric rows: before restart=%d, after restart=%d — an already-terminal step was re-reported and persistTaskMetrics ran again (AA regression)", before, after)
	}
}

// TestK8sE2E_ExamplePipelines runs the example YAML files through the
// direct-runtime K8s dispatch path against a real K8s cluster.
func TestK8sE2E_ExamplePipelines(t *testing.T) {
	requireKubectlCluster(t)

	image := os.Getenv("PIPER_K8S_E2E_IMAGE")
	if image == "" {
		image = "piper/piper:e2e"
	}

	cases := []struct {
		name       string
		yamlFile   string
		wantStatus string
	}{
		{
			name:       "basics/simple",
			yamlFile:   "examples/basics/simple.yaml",
			wantStatus: "success",
		},
		{
			name:       "basics/parallel",
			yamlFile:   "examples/basics/parallel.yaml",
			wantStatus: "success",
		},
		{
			name:       "basics/retry",
			yamlFile:   "examples/basics/retry.yaml",
			wantStatus: "failed", // intentionally always fails
		},
		{
			name:       "artifacts",
			yamlFile:   "examples/artifacts/pipeline.yaml",
			wantStatus: "success",
		},
		{
			name:       "kubernetes/multi-image",
			yamlFile:   "examples/kubernetes/pipeline.yaml",
			wantStatus: "success",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			yamlBytes, err := os.ReadFile(filepath.Join(repoRoot, tc.yamlFile))
			if err != nil {
				t.Fatalf("read %s: %v", tc.yamlFile, err)
			}

			ns := fmt.Sprintf("piper-e2e-%d", time.Now().UnixNano())
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()

			kubectl(t, "create", "namespace", ns)
			t.Cleanup(func() {
				cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), time.Minute)
				defer cleanupCancel()
				_, _ = kubectlContext(cleanupCtx, nil, "delete", "namespace", ns, "--ignore-not-found=true")
			})

			applyK8sE2EServerManifests(t, ns, image)
			waitK8sE2EDeployment(t, ns, "piper-server", 90*time.Second)
			kubectl(t, "-n", ns, "rollout", "status", "deployment/seaweedfs", "--timeout=60s")
			waitK8sE2ES3Setup(t, ns)

			localPort := freeK8sE2EPort(t)
			pfCtx, pfCancel := context.WithCancel(ctx)
			defer pfCancel()
			pf := exec.CommandContext(pfCtx, "kubectl", "-n", ns, "port-forward", "svc/piper-server", fmt.Sprintf("%d:8080", localPort))
			pf.Stdout = os.Stderr
			pf.Stderr = os.Stderr
			if err := pf.Start(); err != nil {
				t.Fatalf("start port-forward: %v", err)
			}
			t.Cleanup(func() { pfCancel(); _ = pf.Wait() })

			serverURL := fmt.Sprintf("http://127.0.0.1:%d", localPort)
			waitK8sE2EHTTP(t, serverURL+"/health", 30*time.Second)
			k8sE2ECreateProject(t, serverURL)

			runID := k8sE2EPostRun(t, serverURL, k8sE2EPipelineYAML(t, yamlBytes, ns))
			t.Logf("submitted run %s (want=%s)", runID, tc.wantStatus)

			if !waitK8sE2ERunStatus(t, serverURL, runID, tc.wantStatus, 2*time.Minute) {
				dumpK8sE2EDebug(t, ns)
				t.Fatalf("run %s did not reach %q", runID, tc.wantStatus)
			}
			t.Logf("run %s reached %q", runID, tc.wantStatus)
		})
	}
}

// TestK8sE2E_MultiDomainWorkloads verifies direct-runtime K8s dispatch across
// all three workload families in one pass — pipeline, serving, and notebook —
// and exercises the local-store artifact path that ties them together:
// notebook PVC -> pipeline Job reading from it -> pipeline artifact upload to
// the built-in HTTP store -> serving container downloading that artifact.
func TestK8sE2E_MultiDomainWorkloads(t *testing.T) {
	requireKubectlCluster(t)

	piperImage := os.Getenv("PIPER_K8S_E2E_IMAGE")
	if piperImage == "" {
		piperImage = "piper/piper:e2e"
	}
	nbImage := os.Getenv("PIPER_K8S_E2E_NOTEBOOK_IMAGE")
	if nbImage == "" {
		nbImage = "jupyter/minimal-notebook:latest"
	}

	ns := fmt.Sprintf("piper-multi-e2e-%d", time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	kubectl(t, "create", "namespace", ns)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), time.Minute)
		defer cleanupCancel()
		_, _ = kubectlContext(cleanupCtx, nil, "delete", "namespace", ns, "--ignore-not-found=true")
	})

	applyK8sE2EServerManifests(t, ns, piperImage)
	waitK8sE2EDeployment(t, ns, "piper-server", 90*time.Second)
	kubectl(t, "-n", ns, "rollout", "status", "deployment/seaweedfs", "--timeout=60s")
	waitK8sE2ES3Setup(t, ns)

	localPort := freeK8sE2EPort(t)
	pfCtx, pfCancel := context.WithCancel(ctx)
	defer pfCancel()
	pf := exec.CommandContext(pfCtx, "kubectl", "-n", ns, "port-forward", "svc/piper-server", fmt.Sprintf("%d:8080", localPort))
	pf.Stdout = os.Stderr
	pf.Stderr = os.Stderr
	if err := pf.Start(); err != nil {
		t.Fatalf("start port-forward: %v", err)
	}
	t.Cleanup(func() { pfCancel(); _ = pf.Wait() })

	serverURL := fmt.Sprintf("http://127.0.0.1:%d", localPort)
	waitK8sE2EHTTP(t, serverURL+"/health", 30*time.Second)
	k8sE2ECreateProject(t, serverURL)

	runID := k8sE2EPostRun(t, serverURL, fmt.Sprintf(`
apiVersion: piper/v1
kind: Pipeline
metadata:
  name: k8s-multi-e2e
spec:
  defaults:
    driver:
      placement:
        runtime: k8s
      k8s:
        image: alpine:3.20
        namespace: %[1]s
  steps:
    - name: smoke
      run:
        command: ["sh", "-c", "echo k8s-multi-e2e-ok"]
`, ns))
	if !waitK8sE2ERunStatus(t, serverURL, runID, "success", 2*time.Minute) {
		dumpK8sE2EDebug(t, ns)
		t.Fatalf("pipeline run %s did not reach success", runID)
	}
	if out := kubectl(t, "-n", ns, "get", "jobs", "-l", "app.kubernetes.io/managed-by=piper,piper.io/step-name=smoke", "--no-headers"); strings.TrimSpace(out) == "" {
		t.Fatalf("expected a direct-runtime pipeline Job for step 'smoke', got:\n%s", out)
	}

	k8sE2EPostUpload(t, serverURL, "e2e-model", "model.txt", "upload-model")
	k8sE2EPostService(t, serverURL, fmt.Sprintf(`
apiVersion: piper/v1
kind: ModelService
metadata:
  name: multi-serving
spec:
  model:
    from_upload: e2e-model
  run:
    command: ["nc", "-lk", "-p", "8080", "-e", "true"]
    port: 8080
  driver:
    placement:
      runtime: k8s
    k8s:
      image: alpine:3.20
      namespace: %s
`, ns))
	waitK8sE2EServingResources(t, ns, k8sE2EServingResourceName("multi-serving"), 2*time.Minute)
	t.Log("initial serving resources created")

	const nbName = "multi-notebook"
	nbYAML := fmt.Sprintf("apiVersion: piper/v1\nkind: Notebook\nmetadata:\n  name: %s\nspec:\n  volume:\n    size: 1Gi\n  driver:\n    placement:\n      runtime: k8s\n    k8s:\n      image: %s\n      namespace: %s\n", nbName, nbImage, ns)
	t.Log("creating multi-domain notebook")
	k8sE2EPostNotebook(t, serverURL, nbYAML, "")
	if !waitK8sE2ENotebookStatus(t, serverURL, nbName, "running", k8sE2ENotebookReadyTimeout) {
		dumpK8sE2EDebug(t, ns)
		t.Fatalf("notebook %s did not reach running", nbName)
	}
	if out := kubectl(t, "-n", ns, "get", "statefulset,svc,pvc", "--no-headers"); !strings.Contains(out, "piper-nb-"+k8sE2EProjectID+"-"+nbName) {
		dumpK8sE2EDebug(t, ns)
		t.Fatalf("expected notebook resources, got:\n%s", out)
	}

	// Exercise the local-store path end to end: notebook PVC -> pipeline
	// snapshot -> master /store -> pipeline Job reads it -> pipeline artifact
	// -> serving container downloads it into servingdriver.ContainerModelDir.
	nb := k8sE2EGetNotebook(t, serverURL, nbName)
	volumeID, _ := nb["volume_id"].(string)
	if volumeID == "" {
		t.Fatal("notebook volume_id is empty")
	}
	notebookPod := "piper-nb-" + k8sE2EProjectID + "-" + nbName + "-0"
	kubectl(t, "-n", ns, "exec", notebookPod, "--", "sh", "-c",
		`printf '%s\n' '#!/bin/sh' 'test -f pipeline_entry.sh' 'printf local-store-model > "$PIPER_OUTPUT_DIR/model.txt"' > /home/jovyan/work/pipeline_entry.sh`)

	templateBody, _ := json.Marshal(map[string]any{
		"volume_id": volumeID,
		"yaml": fmt.Sprintf(`
apiVersion: piper/v1
kind: Pipeline
metadata:
  name: local-store-snapshot
spec:
  defaults:
    driver:
      placement:
        runtime: k8s
      k8s:
        image: alpine:3.20
        namespace: %s
  steps:
    - name: train
      run:
        source: local
        path: pipeline_entry.sh
        command: ["sh", "pipeline_entry.sh"]
      outputs:
        - name: model
          path: model.txt
`, ns),
	})
	templateResp, err := http.Post(serverURL+k8sE2EProjectBase()+"/pipeline-templates", "application/json", bytes.NewReader(templateBody)) //nolint:noctx
	if err != nil {
		t.Fatal(err)
	}
	if templateResp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(templateResp.Body)
		templateResp.Body.Close()
		t.Fatalf("POST /pipelines status=%d: %s", templateResp.StatusCode, body)
	}
	var createdTemplate struct {
		ID         string `json:"id"`
		SnapshotID string `json:"snapshot_id"`
	}
	if err := json.NewDecoder(templateResp.Body).Decode(&createdTemplate); err != nil {
		templateResp.Body.Close()
		t.Fatal(err)
	}
	templateResp.Body.Close()
	if createdTemplate.ID == "" || createdTemplate.SnapshotID == "" {
		t.Fatalf("template snapshot metadata is incomplete: %+v", createdTemplate)
	}

	// The snapshot is not readable by users (/store is workload-only), so prove
	// it through the run: rewrite the live notebook file after the template was
	// created. The run must still write the snapshotted content, which the
	// serving check at the end asserts.
	kubectl(t, "-n", ns, "exec", notebookPod, "--", "sh", "-c",
		`printf '%s\n' '#!/bin/sh' 'printf live-volume-model > "$PIPER_OUTPUT_DIR/model.txt"' > /home/jovyan/work/pipeline_entry.sh`)

	triggerResp, err := http.Post(serverURL+k8sE2EProjectBase()+"/pipeline-templates/"+createdTemplate.ID+"/run", "application/json", bytes.NewReader([]byte(`{}`))) //nolint:noctx
	if err != nil {
		t.Fatal(err)
	}
	if triggerResp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(triggerResp.Body)
		triggerResp.Body.Close()
		t.Fatalf("POST template run status=%d: %s", triggerResp.StatusCode, body)
	}
	var triggered struct {
		RunID string `json:"run_id"`
	}
	if err := json.NewDecoder(triggerResp.Body).Decode(&triggered); err != nil {
		triggerResp.Body.Close()
		t.Fatal(err)
	}
	triggerResp.Body.Close()
	if !waitK8sE2ERunStatus(t, serverURL, triggered.RunID, "success", 2*time.Minute) {
		dumpK8sE2EDebug(t, ns)
		t.Fatalf("snapshot-backed run %s did not reach success", triggered.RunID)
	}

	k8sE2EPostService(t, serverURL, fmt.Sprintf(`
apiVersion: piper/v1
kind: ModelService
metadata:
  name: local-store-serving
spec:
  model:
    from_artifact:
      pipeline: local-store-snapshot
      step: train
      artifact: model
      run: %s
  run:
    command: ["sh", "-c", "test -f %s/model.txt && nc -lk -p 8080 -e true"]
    port: 8080
  driver:
    placement:
      runtime: k8s
    k8s:
      image: alpine:3.20
      namespace: %s
`, triggered.RunID, servingdriver.ContainerModelDir, ns))
	servingName := k8sE2EServingResourceName("local-store-serving")
	waitK8sE2EDeployment(t, ns, servingName, 2*time.Minute)
	modelContents := strings.TrimSpace(kubectl(t, "-n", ns, "exec", "deployment/"+servingName, "-c", "serving", "--", "cat", servingdriver.ContainerModelDir+"/model.txt"))
	if modelContents != "local-store-model" {
		t.Fatalf("downloaded serving artifact = %q, want local-store-model from the template snapshot", modelContents)
	}
}

// TestK8sE2E_Guide runs the manifests of docs/guide/pod-template.md. Each fails
// unless its template reached the pod.
func TestK8sE2E_Guide(t *testing.T) {
	requireKubectlCluster(t)
	piperImage := os.Getenv("PIPER_K8S_E2E_IMAGE")
	if piperImage == "" {
		piperImage = "piper/piper:e2e"
	}
	ns := fmt.Sprintf("piper-guide-e2e-%d", time.Now().UnixNano())
	kubectl(t, "create", "namespace", ns)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_, _ = kubectlContext(ctx, nil, "delete", "namespace", ns, "--ignore-not-found=true")
	})
	applyK8sE2EServerManifests(t, ns, piperImage)
	waitK8sE2EDeployment(t, ns, "piper-server", 90*time.Second)
	kubectl(t, "-n", ns, "rollout", "status", "deployment/seaweedfs", "--timeout=60s")
	waitK8sE2ES3Setup(t, ns)

	port := freeK8sE2EPort(t)
	pfCtx, pfCancel := context.WithCancel(context.Background())
	pf := exec.CommandContext(pfCtx, "kubectl", "-n", ns, "port-forward", "svc/piper-server", fmt.Sprintf("%d:8080", port))
	if err := pf.Start(); err != nil {
		t.Fatalf("start port-forward: %v", err)
	}
	t.Cleanup(func() { pfCancel(); _ = pf.Wait() })
	serverURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	waitK8sE2EHTTP(t, serverURL+"/health", 30*time.Second)
	k8sE2ECreateProject(t, serverURL)

	guide := func(name string) string {
		data, err := os.ReadFile(filepath.Join(repoRoot, "examples/guide", name))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(string(data), "namespace: piper\n", "namespace: "+ns+"\n")
		if !strings.Contains(text, ns) {
			t.Fatalf("%s names no namespace to replace", name)
		}
		return text
	}

	runID := k8sE2EPostRun(t, serverURL, guide("pod-template.yaml"))
	if !waitK8sE2ERunStatus(t, serverURL, runID, "success", 2*time.Minute) {
		dumpK8sE2EDebug(t, ns)
		t.Fatal("the pipeline of the guide did not succeed")
	}

	k8sE2EPostUpload(t, serverURL, "guide-model", "model.txt", "guide")
	k8sE2EPostService(t, serverURL, guide("pod-template-service.yaml"))
	serving := k8sE2EServingResourceName("guide-pod-template")
	waitK8sE2EDeployment(t, ns, serving, 2*time.Minute)
	if got := kubectl(t, "-n", ns, "get", "deployment", serving, "-o", `jsonpath={.spec.template.metadata.annotations.prometheus\.io/scrape}`); got != "true" {
		t.Fatalf("annotation of the template = %q", got)
	}

	k8sE2EPostNotebook(t, serverURL, guide("pod-template-notebook.yaml"), "")
	if !waitK8sE2ENotebookStatus(t, serverURL, "guide-pod-template", "running", k8sE2ENotebookReadyTimeout) {
		dumpK8sE2EDebug(t, ns)
		t.Fatal("the notebook of the guide is not running")
	}
}

func requireKubectlCluster(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("kubectl"); err != nil {
		t.Skip("kubectl not found; skipping k8s_e2e")
	}
	if out, err := exec.Command("kubectl", "cluster-info").CombinedOutput(); err != nil {
		t.Skipf("kubectl cannot reach a cluster; skipping k8s_e2e: %v\n%s", err, out)
	}
}

// applyK8sE2EServerManifests deploys a single piper-server Deployment
// configured with runtime.type: k8s (direct, in-process K8s dispatch — the
// server itself creates/watches Jobs, Deployments, and StatefulSets in this
// namespace; there is no separate worker Deployment or tunnel), plus a
// SeaweedFS-backed S3 store. Pods reach /store on the server's workload
// listener through the piper-workload Service (runtime.workload_url).
func applyK8sE2EServerManifests(t *testing.T, ns, piperImage string) {
	t.Helper()
	manifest := fmt.Sprintf(`
apiVersion: v1
kind: ServiceAccount
metadata:
  name: piper-server
  namespace: %[1]s
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: piper-server
  namespace: %[1]s
rules:
  - apiGroups: ["apps"]
    resources: ["deployments", "statefulsets"]
    verbs: ["create", "delete", "get", "list", "patch", "update", "watch"]
  - apiGroups: ["batch"]
    resources: ["jobs"]
    verbs: ["create", "delete", "get", "list", "patch", "update", "watch"]
  - apiGroups: [""]
    resources: ["persistentvolumeclaims", "services", "secrets"]
    verbs: ["create", "delete", "get", "list", "patch", "update", "watch"]
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["create", "delete", "get", "list", "update", "watch"]
  - apiGroups: [""]
    resources: ["pods/exec"]
    verbs: ["create"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: piper-server
  namespace: %[1]s
subjects:
  - kind: ServiceAccount
    name: piper-server
    namespace: %[1]s
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: piper-server
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: piper-config
  namespace: %[1]s
data:
  piper.yaml: |
    version: 4
    server:
      http_addr: :8080
      data_dir: /tmp/piper-outputs
      allow_insecure_trusted_mode: true
      allow_insecure_dev_key: true
      db:
        control:
          path: /var/lib/piper/control.db
        execution:
          path: /var/lib/piper/execution.db
    runtime:
      type: k8s
      namespaces: [%[1]s]
      in_cluster: true
      workload_addr: :8081
      workload_url: http://piper-workload.%[1]s.svc.cluster.local:8081
      pipeline_runner:
        image: %[2]q
        image_pull_policy: IfNotPresent
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: piper-server
  namespace: %[1]s
spec:
  replicas: 1
  selector:
    matchLabels:
      app: piper-server
  template:
    metadata:
      labels:
        app: piper-server
    spec:
      serviceAccountName: piper-server
      containers:
        - name: piper
          image: %[2]q
          imagePullPolicy: IfNotPresent
          args: ["--config=/etc/piper/piper.yaml", "server"]
          ports:
            - containerPort: 8080
            - containerPort: 8081
          volumeMounts:
            - name: config
              mountPath: /etc/piper
            - name: data
              mountPath: /var/lib/piper
      volumes:
        - name: config
          configMap:
            name: piper-config
        - name: data
          persistentVolumeClaim:
            claimName: piper-server-data
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: piper-server-data
  namespace: %[1]s
spec:
  accessModes: ["ReadWriteOnce"]
  resources:
    requests:
      storage: 200Mi
---
apiVersion: v1
kind: Service
metadata:
  name: piper-server
  namespace: %[1]s
spec:
  selector:
    app: piper-server
  ports:
    - name: http
      port: 8080
      targetPort: 8080
---
apiVersion: v1
kind: Service
metadata:
  name: piper-workload
  namespace: %[1]s
spec:
  selector:
    app: piper-server
  ports:
    - name: workload
      port: 8081
      targetPort: 8081
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: seaweedfs
  namespace: %[1]s
spec:
  replicas: 1
  selector:
    matchLabels:
      app: seaweedfs
  template:
    metadata:
      labels:
        app: seaweedfs
    spec:
      containers:
        - name: seaweedfs
          image: chrislusf/seaweedfs:latest
          # Loaded into kind by CI; :latest would otherwise pull every time.
          imagePullPolicy: IfNotPresent
          args: ["server", "-dir=/data", "-s3", "-s3.port=9000"]
          ports:
            - containerPort: 9000
---
apiVersion: v1
kind: Service
metadata:
  name: seaweedfs
  namespace: %[1]s
spec:
  selector:
    app: seaweedfs
  ports:
    - name: s3
      port: 9000
      targetPort: 9000
---
apiVersion: batch/v1
kind: Job
metadata:
  name: s3-setup
  namespace: %[1]s
spec:
  template:
    spec:
      restartPolicy: OnFailure
      containers:
        # SeaweedFS without an s3 config accepts anonymous requests, so a
        # plain PUT creates the bucket; its own image already has curl. 409
        # means an earlier attempt already created it.
        - name: create-bucket
          image: chrislusf/seaweedfs:latest
          imagePullPolicy: IfNotPresent
          command:
            - /bin/sh
            - -c
            - |
              until code=$(curl -s -o /dev/null -w '%%{http_code}' --max-time 10 -X PUT http://seaweedfs:9000/piper-artifacts) &&
                { [ "$code" = 200 ] || [ "$code" = 409 ]; }; do
                echo "create bucket: HTTP $code, retrying"
                sleep 2
              done
`, ns, piperImage)
	kubectlInput(t, manifest, "apply", "-f", "-")
}

func kubectl(t *testing.T, args ...string) string {
	t.Helper()
	out, err := kubectlContext(context.Background(), nil, args...)
	if err != nil {
		t.Fatalf("kubectl %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func kubectlInput(t *testing.T, input string, args ...string) string {
	t.Helper()
	out, err := kubectlContext(context.Background(), strings.NewReader(input), args...)
	if err != nil {
		t.Fatalf("kubectl %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func kubectlContext(ctx context.Context, stdin io.Reader, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "kubectl", args...)
	if stdin != nil {
		cmd.Stdin = stdin
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func freeK8sE2EPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}

func waitK8sE2EHTTP(t *testing.T, url string, timeout time.Duration) {
	t.Helper()
	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		resp, err := client.Get(url) //nolint:noctx
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode < 500 {
				return
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("%s not ready within %s", url, timeout)
}

func k8sE2EPipelineYAML(t *testing.T, raw []byte, namespace string) string {
	t.Helper()
	var pl pipeline.Pipeline
	if err := yaml.Unmarshal(raw, &pl); err != nil {
		t.Fatalf("parse pipeline YAML: %v", err)
	}
	if pl.Spec.Defaults == nil {
		pl.Spec.Defaults = &pipeline.PipelineDefaults{}
	}
	pl.Spec.Defaults.Driver.Placement.Runtime = "k8s"
	if pl.Spec.Defaults.Driver.K8s == nil {
		pl.Spec.Defaults.Driver.K8s = &manifest.DriverK8sSpec{}
	}
	if pl.Spec.Defaults.Driver.K8s.Image == "" {
		pl.Spec.Defaults.Driver.K8s.Image = "alpine:3.20"
	}
	pl.Spec.Defaults.Driver.K8s.Namespace = namespace
	// Some example pipelines (e.g. examples/kubernetes/pipeline.yaml) hardcode
	// a step-level driver.k8s.namespace to document a real deployment's fixed
	// namespace — that value always loses to defaults.driver.k8s.namespace, so
	// normalize it here too, or the step would target a namespace this test's
	// disposable cluster never created.
	for i := range pl.Spec.Steps {
		if pl.Spec.Steps[i].Driver.K8s != nil && pl.Spec.Steps[i].Driver.K8s.Namespace != "" {
			pl.Spec.Steps[i].Driver.K8s.Namespace = namespace
		}
	}

	out, err := yaml.Marshal(&pl)
	if err != nil {
		t.Fatalf("marshal pipeline YAML: %v", err)
	}
	return string(out)
}

const k8sE2EProjectID = "e2e"
const k8sE2ENotebookReadyTimeout = 4 * time.Minute

func k8sE2EProjectBase() string { return "/api/projects/" + k8sE2EProjectID }

func k8sE2EServingResourceName(name string) string {
	return k8sE2EProjectID + "--" + name
}

func k8sE2ECreateProject(t *testing.T, serverURL string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"id": k8sE2EProjectID, "name": "E2E"})
	resp, err := http.Post(serverURL+"/api/projects", "application/json", bytes.NewReader(body)) //nolint:noctx
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusConflict {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("create project status=%d: %s", resp.StatusCode, b)
	}
}

func k8sE2EPostRun(t *testing.T, serverURL, pipelineYAML string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"yaml": pipelineYAML})
	resp, err := http.Post(serverURL+k8sE2EProjectBase()+"/runs", "application/json", bytes.NewReader(body)) //nolint:noctx
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST /runs status=%d body=%s", resp.StatusCode, b)
	}
	var result struct {
		RunID string `json:"run_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.RunID == "" {
		t.Fatal("run_id is empty")
	}
	return result.RunID
}

// k8sE2EPostUpload creates a one-file upload (POST /uploads).
func k8sE2EPostUpload(t *testing.T, serverURL, name, path, content string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.WriteField("name", name); err != nil {
		t.Fatal(err)
	}
	fw, err := w.CreateFormFile("files", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(serverURL+k8sE2EProjectBase()+"/uploads", w.FormDataContentType(), &buf) //nolint:noctx
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST /uploads status=%d body=%s", resp.StatusCode, b)
	}
}

func k8sE2EPostService(t *testing.T, serverURL, serviceYAML string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"yaml": serviceYAML})
	resp, err := http.Post(serverURL+k8sE2EProjectBase()+"/services", "application/json", bytes.NewReader(body)) //nolint:noctx
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST /services status=%d body=%s", resp.StatusCode, b)
	}
}

func waitK8sE2ERunStatus(t *testing.T, serverURL, runID, want string, timeout time.Duration) bool {
	t.Helper()
	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		resp, err := client.Get(serverURL + k8sE2EProjectBase() + "/runs/" + runID) //nolint:noctx
		if err == nil {
			var result struct {
				Run struct {
					Status string `json:"status"`
				} `json:"run"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&result)
			resp.Body.Close()
			if result.Run.Status == want {
				return true
			}
			if result.Run.Status == "failed" || result.Run.Status == "canceled" {
				t.Logf("run reached terminal status %q", result.Run.Status)
				return false
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return false
}

// waitK8sE2ES3Setup waits for the bucket Job and, if it doesn't finish,
// dumps its pod state and logs before failing (an image pull or a stuck
// request is otherwise invisible).
func waitK8sE2ES3Setup(t *testing.T, ns string) {
	t.Helper()
	out, err := kubectlContext(context.Background(), nil, "-n", ns, "wait", "job/s3-setup", "--for=condition=complete", "--timeout=90s")
	if err == nil {
		return
	}
	for _, args := range [][]string{
		{"-n", ns, "get", "pods,jobs", "-o", "wide"},
		{"-n", ns, "describe", "pods", "-l", "job-name=s3-setup"},
		{"-n", ns, "logs", "job/s3-setup", "--all-containers=true", "--tail=50"},
	} {
		dump, _ := kubectlContext(context.Background(), nil, args...)
		t.Logf("kubectl %s\n%s", strings.Join(args, " "), dump)
	}
	t.Fatalf("job/s3-setup did not complete: %v\n%s", err, out)
}

func dumpK8sE2EDebug(t *testing.T, ns string) {
	t.Helper()
	for _, args := range [][]string{
		{"-n", ns, "get", "pods,jobs", "-o", "wide"},
		{"-n", ns, "describe", "pods"},
		{"-n", ns, "logs", "-l", "app=piper-server", "--tail=200"},
		{"-n", ns, "logs", "-l", "app.kubernetes.io/managed-by=piper", "--all-containers=true", "--tail=200"},
	} {
		out, err := kubectlContext(context.Background(), nil, args...)
		if err != nil {
			t.Logf("kubectl %s failed: %v\n%s", strings.Join(args, " "), err, out)
			continue
		}
		t.Logf("kubectl %s\n%s", strings.Join(args, " "), out)
	}
}

func waitK8sE2EDeployment(t *testing.T, ns, name string, timeout time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout+10*time.Second)
	defer cancel()
	out, err := kubectlContext(
		ctx,
		nil,
		"-n", ns,
		"rollout", "status",
		"deployment/"+name,
		"--timeout="+timeout.String(),
	)
	if err == nil {
		return
	}
	t.Logf("deployment/%s rollout failed: %v\n%s", name, err, out)
	dumpK8sE2EDebug(t, ns)
	t.Fatalf("deployment/%s did not become ready within %s", name, timeout)
}

// ── Notebook K8s E2E ─────────────────────────────────────────────────────────

// TestK8sE2E_NotebookLifecycle verifies the full notebook lifecycle against a
// real K8s cluster: create → running → stop → restart → delete → purge PVC.
// It also verifies that restarting piper-server itself (the sole owner of
// direct-runtime dispatch) does not disturb a running notebook's StatefulSet
// — the notebook Pod is a real, independently-owned K8s resource, not
// something the server keeps alive by staying connected to it.
//
// Prerequisites (in addition to TestK8sE2E_SingleStepJobReportsSuccess):
//
//	docker pull jupyter/minimal-notebook:latest
//	kind load docker-image jupyter/minimal-notebook:latest
//
// Set PIPER_K8S_E2E_NOTEBOOK_IMAGE to override the Jupyter image.
// A workload that keeps crashing is failed, with why, and stays so while
// Kubernetes restarts it: the kubelet shows such a container now as
// terminated, now as waiting, now as running.
func TestK8sE2E_CrashingWorkloadsStayFailed(t *testing.T) {
	requireKubectlCluster(t)
	piperImage := os.Getenv("PIPER_K8S_E2E_IMAGE")
	if piperImage == "" {
		piperImage = "piper/piper:e2e"
	}
	ns := fmt.Sprintf("piper-crash-e2e-%d", time.Now().UnixNano())
	kubectl(t, "create", "namespace", ns)
	t.Cleanup(func() {
		_, _ = kubectlContext(context.Background(), nil, "delete", "namespace", ns, "--ignore-not-found=true", "--wait=false")
	})
	applyK8sE2EServerManifests(t, ns, piperImage)
	waitK8sE2EDeployment(t, ns, "piper-server", 90*time.Second)
	kubectl(t, "-n", ns, "rollout", "status", "deployment/seaweedfs", "--timeout=60s")
	waitK8sE2ES3Setup(t, ns)

	localPort := freeK8sE2EPort(t)
	pf := exec.Command("kubectl", "-n", ns, "port-forward", "svc/piper-server", fmt.Sprintf("%d:8080", localPort))
	if err := pf.Start(); err != nil {
		t.Fatalf("start port-forward: %v", err)
	}
	t.Cleanup(func() { _ = pf.Process.Kill(); _ = pf.Wait() })
	serverURL := fmt.Sprintf("http://127.0.0.1:%d", localPort)
	waitK8sE2EHTTP(t, serverURL+"/health", 30*time.Second)
	k8sE2ECreateProject(t, serverURL)
	k8sE2EPostUpload(t, serverURL, "crash-model", "model.txt", "m")

	const driver = "  driver:\n    placement:\n      runtime: k8s\n    k8s:\n      image: alpine:3.20\n      namespace: %s\n"
	k8sE2EPostService(t, serverURL, fmt.Sprintf("apiVersion: piper/v1\nkind: ModelService\nmetadata:\n  name: crash\nspec:\n  model:\n    from_upload: crash-model\n  run:\n    command: [\"sh\", \"-c\", \"sleep 3; exit 3\"]\n    port: 8080\n"+driver, ns))
	// The image has no Jupyter, so its container cannot start.
	k8sE2EPostNotebook(t, serverURL, fmt.Sprintf("apiVersion: piper/v1\nkind: Notebook\nmetadata:\n  name: crash\nspec:\n  volume:\n    size: 1Gi\n"+driver, ns), "")

	get := func(t *testing.T, path string) (status, reason string) {
		resp, err := http.Get(serverURL + k8sE2EProjectBase() + path) //nolint:noctx
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var row struct{ Status, Reason string }
		if err := json.NewDecoder(resp.Body).Decode(&row); err != nil {
			t.Fatal(err)
		}
		return row.Status, row.Reason
	}
	for path, want := range map[string]string{"/services/crash": "exited with code 3", "/notebooks/crash": "StartError"} {
		t.Run(strings.Trim(path, "/"), func(t *testing.T) {
			t.Parallel()
			failed := false
			for end := time.Now().Add(75 * time.Second); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
				status, reason := get(t, path)
				switch {
				case status == "failed":
					if !strings.Contains(reason, want) {
						t.Fatalf("reason = %q, want %q in it", reason, want)
					}
					failed = true
				case failed || status == "running":
					t.Fatalf("status = %q (failed before: %v)", status, failed)
				}
			}
			if !failed {
				t.Fatal("never failed")
			}
		})
	}
}

func TestK8sE2E_NotebookLifecycle(t *testing.T) {
	requireKubectlCluster(t)

	piperImage := os.Getenv("PIPER_K8S_E2E_IMAGE")
	if piperImage == "" {
		piperImage = "piper/piper:e2e"
	}
	nbImage := os.Getenv("PIPER_K8S_E2E_NOTEBOOK_IMAGE")
	if nbImage == "" {
		nbImage = "jupyter/minimal-notebook:latest"
	}

	ns := fmt.Sprintf("piper-nb-e2e-%d", time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	kubectl(t, "create", "namespace", ns)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), time.Minute)
		defer cleanupCancel()
		_, _ = kubectlContext(cleanupCtx, nil, "delete", "namespace", ns, "--ignore-not-found=true")
	})

	applyK8sE2EServerManifests(t, ns, piperImage)
	waitK8sE2EDeployment(t, ns, "piper-server", 90*time.Second)
	kubectl(t, "-n", ns, "rollout", "status", "deployment/seaweedfs", "--timeout=60s")
	waitK8sE2ES3Setup(t, ns)

	localPort := freeK8sE2EPort(t)
	pfCtx, pfCancel := context.WithCancel(ctx)
	pf := exec.CommandContext(pfCtx, "kubectl", "-n", ns, "port-forward", "svc/piper-server", fmt.Sprintf("%d:8080", localPort))
	pf.Stdout = os.Stderr
	pf.Stderr = os.Stderr
	if err := pf.Start(); err != nil {
		t.Fatalf("start port-forward: %v", err)
	}
	t.Cleanup(func() { pfCancel(); _ = pf.Wait() })

	serverURL := fmt.Sprintf("http://127.0.0.1:%d", localPort)
	waitK8sE2EHTTP(t, serverURL+"/health", 30*time.Second)
	k8sE2ECreateProject(t, serverURL)

	const nbName = "e2e-notebook"
	nbYAML := fmt.Sprintf("apiVersion: piper/v1\nkind: Notebook\nmetadata:\n  name: %s\nspec:\n  volume:\n    size: 1Gi\n  driver:\n    placement:\n      runtime: k8s\n    k8s:\n      image: %s\n      namespace: %s\n", nbName, nbImage, ns)

	k8sE2EPostNotebook(t, serverURL, nbYAML, "")
	t.Logf("notebook %s created, waiting for running...", nbName)
	if !waitK8sE2ENotebookStatus(t, serverURL, nbName, "running", k8sE2ENotebookReadyTimeout) {
		dumpK8sE2EDebug(t, ns)
		t.Fatalf("notebook %s did not reach running", nbName)
	}
	t.Logf("notebook %s is running", nbName)

	nb := k8sE2EGetNotebook(t, serverURL, nbName)
	if ep, _ := nb["endpoint"].(string); ep == "" {
		t.Errorf("notebook endpoint is empty: %v", nb)
	}
	volID, _ := nb["volume_id"].(string)
	if volID == "" {
		t.Fatal("notebook volume_id is empty")
	}

	// Restart piper-server itself. The notebook StatefulSet belongs to
	// Kubernetes, so the server coming back up must not recreate or
	// terminate the notebook pod — only re-observe its existing state.
	podName := "piper-nb-" + k8sE2EProjectID + "-" + nbName + "-0"
	podUID := strings.TrimSpace(kubectl(t, "-n", ns, "get", "pod", podName, "-o", "jsonpath={.metadata.uid}"))
	kubectl(t, "-n", ns, "rollout", "restart", "deployment/piper-server")
	waitK8sE2EDeployment(t, ns, "piper-server", 90*time.Second)

	// kubectl port-forward svc/X binds to whichever pod backed the service
	// at the moment it started; a rollout restart replaces that pod out from
	// under the tunnel ("lost connection to pod"), so it must be torn down
	// and re-established against the new pod before polling health again.
	pfCancel()
	_ = pf.Wait()
	pfCtx, pfCancel = context.WithCancel(ctx)
	pf = exec.CommandContext(pfCtx, "kubectl", "-n", ns, "port-forward", "svc/piper-server", fmt.Sprintf("%d:8080", localPort))
	pf.Stdout = os.Stderr
	pf.Stderr = os.Stderr
	if err := pf.Start(); err != nil {
		t.Fatalf("restart port-forward: %v", err)
	}
	t.Cleanup(func() { pfCancel(); _ = pf.Wait() })

	waitK8sE2EHTTP(t, serverURL+"/health", 30*time.Second)
	podUIDAfterServerRestart := strings.TrimSpace(kubectl(t, "-n", ns, "get", "pod", podName, "-o", "jsonpath={.metadata.uid}"))
	if podUIDAfterServerRestart != podUID {
		t.Fatalf("notebook pod changed after server restart: before=%s after=%s", podUID, podUIDAfterServerRestart)
	}
	if !waitK8sE2ENotebookStatus(t, serverURL, nbName, "running", 2*time.Minute) {
		dumpK8sE2EDebug(t, ns)
		t.Fatalf("notebook %s did not remain running after server restart", nbName)
	}

	// Crash the notebook pod itself. StatefulSet must replace it and the
	// server must report the recovered observed state on its next poll.
	kubectl(t, "-n", ns, "delete", "pod", podName, "--wait=false")
	deadline := time.Now().Add(3 * time.Minute)
	replacementUID := ""
	for time.Now().Before(deadline) {
		out, err := kubectlContext(ctx, nil, "-n", ns, "get", "pod", podName, "-o", "jsonpath={.metadata.uid}")
		if err == nil {
			replacementUID = strings.TrimSpace(out)
			if replacementUID != "" && replacementUID != podUID {
				break
			}
		}
		time.Sleep(time.Second)
	}
	if replacementUID == "" || replacementUID == podUID {
		dumpK8sE2EDebug(t, ns)
		t.Fatalf("StatefulSet did not replace crashed notebook pod")
	}
	kubectl(t, "-n", ns, "wait", "pod/"+podName, "--for=condition=Ready", "--timeout=180s")
	if !waitK8sE2ENotebookStatus(t, serverURL, nbName, "running", 2*time.Minute) {
		dumpK8sE2EDebug(t, ns)
		t.Fatalf("notebook %s did not return to running after pod crash", nbName)
	}

	// Stop.
	k8sE2ENotebookAction(t, serverURL, nbName, "stop")
	if !waitK8sE2ENotebookStatus(t, serverURL, nbName, "stopped", 2*time.Minute) {
		dumpK8sE2EDebug(t, ns)
		t.Fatalf("notebook %s did not reach stopped", nbName)
	}
	t.Logf("notebook %s stopped", nbName)

	// Restart.
	k8sE2ENotebookAction(t, serverURL, nbName, "start")
	if !waitK8sE2ENotebookStatus(t, serverURL, nbName, "running", k8sE2ENotebookReadyTimeout) {
		dumpK8sE2EDebug(t, ns)
		t.Fatalf("notebook %s did not reach running after restart", nbName)
	}
	t.Logf("notebook %s restarted", nbName)

	// Delete (volume becomes released).
	k8sE2EDeleteNotebook(t, serverURL, nbName)
	t.Logf("notebook %s deleted, purging volume %s...", nbName, volID)

	// Purge volume (deletes PVC).
	k8sE2EPurgeVolume(t, serverURL, volID)
	t.Logf("volume %s purged", volID)

	time.Sleep(3 * time.Second)
	out, _ := kubectlContext(ctx, nil, "-n", ns, "get", "pvc", "--no-headers")
	if strings.Contains(out, "piper-nb-vol") {
		t.Errorf("PVC not cleaned up:\n%s", out)
	}
}

// TestK8sE2E_NotebookVolumeReuse creates a notebook, deletes it (volume released),
// then creates a second notebook reusing the same PVC.
func TestK8sE2E_NotebookVolumeReuse(t *testing.T) {
	requireKubectlCluster(t)

	piperImage := os.Getenv("PIPER_K8S_E2E_IMAGE")
	if piperImage == "" {
		piperImage = "piper/piper:e2e"
	}
	nbImage := os.Getenv("PIPER_K8S_E2E_NOTEBOOK_IMAGE")
	if nbImage == "" {
		nbImage = "jupyter/minimal-notebook:latest"
	}

	ns := fmt.Sprintf("piper-nb-e2e-%d", time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	kubectl(t, "create", "namespace", ns)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), time.Minute)
		defer cleanupCancel()
		_, _ = kubectlContext(cleanupCtx, nil, "delete", "namespace", ns, "--ignore-not-found=true")
	})

	applyK8sE2EServerManifests(t, ns, piperImage)
	waitK8sE2EDeployment(t, ns, "piper-server", 90*time.Second)
	kubectl(t, "-n", ns, "rollout", "status", "deployment/seaweedfs", "--timeout=60s")
	waitK8sE2ES3Setup(t, ns)

	localPort := freeK8sE2EPort(t)
	pfCtx, pfCancel := context.WithCancel(ctx)
	defer pfCancel()
	pf := exec.CommandContext(pfCtx, "kubectl", "-n", ns, "port-forward", "svc/piper-server", fmt.Sprintf("%d:8080", localPort))
	pf.Stdout = os.Stderr
	pf.Stderr = os.Stderr
	if err := pf.Start(); err != nil {
		t.Fatalf("start port-forward: %v", err)
	}
	t.Cleanup(func() { pfCancel(); _ = pf.Wait() })

	serverURL := fmt.Sprintf("http://127.0.0.1:%d", localPort)
	waitK8sE2EHTTP(t, serverURL+"/health", 30*time.Second)
	k8sE2ECreateProject(t, serverURL)

	nb1YAML := fmt.Sprintf("apiVersion: piper/v1\nkind: Notebook\nmetadata:\n  name: e2e-nb-1\nspec:\n  volume:\n    size: 1Gi\n  driver:\n    placement:\n      runtime: k8s\n    k8s:\n      image: %s\n      namespace: %s\n", nbImage, ns)
	k8sE2EPostNotebook(t, serverURL, nb1YAML, "")
	if !waitK8sE2ENotebookStatus(t, serverURL, "e2e-nb-1", "running", k8sE2ENotebookReadyTimeout) {
		dumpK8sE2EDebug(t, ns)
		t.Fatalf("first notebook did not reach running")
	}
	nb1 := k8sE2EGetNotebook(t, serverURL, "e2e-nb-1")
	volID, _ := nb1["volume_id"].(string)
	if volID == "" {
		t.Fatal("volume_id is empty")
	}
	t.Logf("first notebook running, volume_id=%s", volID)

	// Verify PVC exists.
	out := kubectl(t, "-n", ns, "get", "pvc", "--no-headers")
	if !strings.Contains(out, "piper-nb-vol") {
		t.Errorf("expected PVC to exist, got:\n%s", out)
	}

	// Delete first notebook — volume becomes released, PVC stays.
	k8sE2EDeleteNotebook(t, serverURL, "e2e-nb-1")
	t.Logf("first notebook deleted, volume %s released", volID)

	// Second notebook reuses the same PVC.
	nb2YAML := fmt.Sprintf("apiVersion: piper/v1\nkind: Notebook\nmetadata:\n  name: e2e-nb-2\nspec:\n  driver:\n    placement:\n      runtime: k8s\n    k8s:\n      image: %s\n      namespace: %s\n", nbImage, ns)
	k8sE2EPostNotebook(t, serverURL, nb2YAML, volID)
	if !waitK8sE2ENotebookStatus(t, serverURL, "e2e-nb-2", "running", k8sE2ENotebookReadyTimeout) {
		dumpK8sE2EDebug(t, ns)
		t.Fatalf("second notebook (volume reuse) did not reach running")
	}
	t.Logf("second notebook running with reused volume %s", volID)

	// Cleanup.
	k8sE2EDeleteNotebook(t, serverURL, "e2e-nb-2")
	k8sE2EPurgeVolume(t, serverURL, volID)
}

// ── Notebook helpers ──────────────────────────────────────────────────────────

func k8sE2EPostNotebook(t *testing.T, serverURL, notebookYAML, volumeID string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"yaml": notebookYAML, "volume_id": volumeID})
	resp, err := http.Post(serverURL+k8sE2EProjectBase()+"/notebooks", "application/json", bytes.NewReader(body)) //nolint:noctx
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST /notebooks status=%d: %s", resp.StatusCode, b)
	}
}

func waitK8sE2ENotebookStatus(t *testing.T, serverURL, name, want string, timeout time.Duration) bool {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(timeout)
	lastStatus := ""
	lastBody := ""
	for time.Now().Before(deadline) {
		resp, err := client.Get(serverURL + k8sE2EProjectBase() + "/notebooks/" + name) //nolint:noctx
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			lastBody = string(body)
			var result map[string]any
			_ = json.Unmarshal(body, &result)
			status, _ := result["status"].(string)
			lastStatus = status
			if status == want {
				return true
			} else if status == "failed" {
				t.Logf("notebook %s reached terminal status 'failed'", name)
				return false
			}
		}
		time.Sleep(2 * time.Second)
	}
	t.Logf("notebook %s did not reach %q within %s; last status=%q body=%s", name, want, timeout, lastStatus, lastBody)
	return false
}

func k8sE2EGetNotebook(t *testing.T, serverURL, name string) map[string]any {
	t.Helper()
	resp, err := http.Get(serverURL + k8sE2EProjectBase() + "/notebooks/" + name) //nolint:noctx
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	return result
}

func k8sE2ENotebookAction(t *testing.T, serverURL, name, action string) {
	t.Helper()
	resp, err := http.Post(serverURL+k8sE2EProjectBase()+"/notebooks/"+name+"/"+action, "application/json", nil) //nolint:noctx
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST /notebooks/%s/%s status=%d: %s", name, action, resp.StatusCode, b)
	}
}

func k8sE2EDeleteNotebook(t *testing.T, serverURL, name string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodDelete, serverURL+k8sE2EProjectBase()+"/notebooks/"+name, nil) //nolint:noctx
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("DELETE /notebooks/%s status=%d: %s", name, resp.StatusCode, b)
	}
}

func k8sE2EPurgeVolume(t *testing.T, serverURL, volumeID string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodDelete, serverURL+k8sE2EProjectBase()+"/notebook-volumes/"+volumeID, nil) //nolint:noctx
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("DELETE /notebook-volumes/%s status=%d: %s", volumeID, resp.StatusCode, b)
	}
}

func waitK8sE2EServingResources(t *testing.T, ns, name string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		out, err := kubectlContext(context.Background(), nil, "-n", ns, "get", "deploy,svc", name, "--no-headers")
		if err == nil && strings.Contains(out, name) {
			return
		}
		time.Sleep(2 * time.Second)
	}
	dumpK8sE2EDebug(t, ns)
	t.Fatalf("serving resources for %q not created within %s", name, timeout)
}
