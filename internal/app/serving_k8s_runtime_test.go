package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/serving"
)

// TestServingK8sDirectRuntimeLifecycle proves the Serving K8s
// direct-runtime prerequisite: a ModelService deployed through the real
// HTTP API on a Piper configured with Runtime.Type=k8s must be launched by
// pkg/serving/dispatch/localdriver/k8s directly (no remote worker/tunnel
// involved) as a Deployment+Service, reach status=running once the
// Deployment becomes ready (observed by the background Observe loop, not
// trusted from Deploy's synchronous return — even though
// serving.Manager.Deploy itself is synchronous, unlike notebook.Manager),
// expose a plain cluster-DNS endpoint, and be cleanly deleted. The model is
// an upload: the pod fetches its folder by key through the init container
// from the built-in store's /store URL.
func TestServingK8sDirectRuntimeLifecycle(t *testing.T) {
	const projectID = "proj-serving-k8s"
	const namespace = "svc-ns"

	client := fake.NewSimpleClientset()
	p := newTestPiper(t, Config{
		OutputDir: t.TempDir(),
		Runtime: RuntimeConfig{
			Type: RuntimeK8s,
			K8s: K8sRuntimeConfig{
				Client: client, Namespaces: []string{namespace},
				PipelineRunnerImage: "piper:test", WorkloadURL: "http://piper.piper.svc:8080",
			},
		},
	})
	if err := p.repos.Project.Create(context.Background(), &project.Project{ID: projectID, Name: projectID}); err != nil {
		t.Fatalf("create project: %v", err)
	}

	router := p.Handler(nil)
	createTestUpload(t, router, projectID, "resnet50", uploadFilePart{"model.txt", "m"})
	upload, err := p.repos.Upload.GetByName(context.Background(), projectID, "resnet50")
	if err != nil || upload == nil {
		t.Fatalf("upload row = %+v, %v", upload, err)
	}

	yaml := `apiVersion: piper/v1
kind: ModelService
metadata:
  name: k8s-svc
spec:
  model:
    from_upload: resnet50
  run:
    command: ["serve"]
    port: 8080
  driver:
    placement:
      runtime: k8s
    k8s:
      image: model-server:latest
      namespace: ` + namespace + `
`
	body, _ := json.Marshal(map[string]string{"yaml": yaml})
	req := httptest.NewRequest(http.MethodPost, "/api/projects/"+projectID+"/services", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("deploy service status = %d, want 201: %s", rec.Code, rec.Body.String())
	}

	depName := ""
	deadline := time.Now().Add(20 * time.Second)
	for {
		deployments, err := client.AppsV1().Deployments(namespace).List(context.Background(), metav1.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if len(deployments.Items) == 1 {
			depName = deployments.Items[0].Name
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("direct-runtime did not create a Deployment for the service")
		}
		time.Sleep(20 * time.Millisecond)
	}

	secret, err := client.CoreV1().Secrets(namespace).Get(context.Background(), depName+"-artifact", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("model fetcher secret: %v", err)
	}
	if got := secret.StringData["artifact-key"]; got != objectkey.Upload(projectID, upload.ID) {
		t.Fatalf("artifact-key = %q, want the upload folder", got)
	}
	if got := secret.StringData["storage-url"]; got != "http://piper.piper.svc:8080/store" {
		t.Fatalf("storage-url = %q, want the built-in store through the workload URL", got)
	}

	// Simulate the pod becoming ready so the background Observe loop reports
	// status=running via ReportStatus -> servingMgr.UpdateStatus.
	deadline = time.Now().Add(5 * time.Second)
	for {
		dep, err := client.AppsV1().Deployments(namespace).Get(context.Background(), depName, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		dep.Status.ReadyReplicas = 1
		if _, err := client.AppsV1().Deployments(namespace).UpdateStatus(context.Background(), dep, metav1.UpdateOptions{}); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("could not mark deployment ready")
		}
		time.Sleep(20 * time.Millisecond)
	}

	deadline = time.Now().Add(20 * time.Second)
	var svc serving.Service
	for {
		getReq := httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/services/k8s-svc", nil)
		getRec := httptest.NewRecorder()
		router.ServeHTTP(getRec, getReq)
		if getRec.Code != http.StatusOK {
			t.Fatalf("get service status = %d: %s", getRec.Code, getRec.Body.String())
		}
		if err := json.NewDecoder(getRec.Body).Decode(&svc); err != nil {
			t.Fatal(err)
		}
		if svc.Status == serving.StatusRunning {
			break
		}
		if svc.Status == serving.StatusFailed {
			t.Fatalf("service reached status=failed")
		}
		if time.Now().After(deadline) {
			t.Fatalf("service did not reach status=running in time, last status=%q", svc.Status)
		}
		time.Sleep(20 * time.Millisecond)
	}

	if svc.RuntimeID != servingK8sLocalRuntimeID {
		t.Fatalf("RuntimeID = %q, want %q (direct-runtime local identity)", svc.RuntimeID, servingK8sLocalRuntimeID)
	}
	if !strings.HasPrefix(svc.Endpoint, "http://") || !strings.HasSuffix(svc.Endpoint, ".svc.cluster.local:8080") {
		t.Fatalf("Endpoint = %q, want a plain cluster-DNS endpoint", svc.Endpoint)
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/api/projects/"+projectID+"/services/k8s-svc", nil)
	delRec := httptest.NewRecorder()
	router.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("delete service status = %d, want 204: %s", delRec.Code, delRec.Body.String())
	}

	getReq := httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/services/k8s-svc", nil)
	getRec := httptest.NewRecorder()
	router.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusNotFound {
		t.Fatalf("get service after delete status = %d, want 404: %s", getRec.Code, getRec.Body.String())
	}
}
