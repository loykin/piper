package k8sdriver

import (
	"context"
	"slices"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/workloadlog"
	"github.com/loykin/piper/internal/workloadlog/logtest"
)

func readLog(t *testing.T, client kubernetes.Interface, svc *serving.Service) []string {
	t.Helper()
	d, _ := newTestDriver(t, client, time.Hour)
	var lines []string
	if err := d.Logs(t.Context(), svc, "", false, func(l workloadlog.Line) error {
		lines = append(lines, l.Text)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return lines
}

// The values of the service's env are hidden. They come from the workload.
func TestServiceLogHidesEnv(t *testing.T) {
	ctx := t.Context()
	cluster := fake.NewSimpleClientset()
	deployer, _ := newTestDriver(t, cluster, time.Hour)
	deployer.cfg.EnvResolver = func(context.Context, string, []manifest.EnvVar) ([]string, error) {
		return []string{"PASSWORD=hunter2-secret"}, nil
	}
	spec := testSpec("proj", "svc")
	spec.Spec.Options.Env = []manifest.EnvVar{{Name: "PASSWORD", ValueFrom: &manifest.EnvVarSource{CredentialRef: &manifest.CredentialRef{Name: "c", Key: "k"}}}}
	if _, err := deployer.Deploy(ctx, spec, fetchModel("", "projects/proj/uploads/u1/"), testYAML); err != nil {
		t.Fatal(err)
	}
	name := servingResourceName("proj", "svc")
	deployment, err := cluster.AppsV1().Deployments("svc-ns").Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	secret, err := cluster.CoreV1().Secrets("svc-ns").Get(ctx, accessSecretName("proj", "svc"), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	deployment.TypeMeta = metav1.TypeMeta{Kind: "Deployment", APIVersion: "apps/v1"}
	secret.TypeMeta = metav1.TypeMeta{Kind: "Secret", APIVersion: "v1"}
	pods := corev1.PodList{TypeMeta: metav1.TypeMeta{Kind: "PodList", APIVersion: "v1"},
		Items: []corev1.Pod{{ObjectMeta: metav1.ObjectMeta{Namespace: "svc-ns", Name: "p", UID: "u1"}}}}
	client := logtest.Kube(t, map[string]any{
		"deployments/" + name: deployment, "secrets/" + secret.Name: secret, "svc-ns/pods": pods,
	}, "2026-12-27T00:00:01Z logging in with hunter2-secret\n")

	got := readLog(t, client, &serving.Service{ProjectID: "proj", Name: "svc", YAML: testYAML})
	if want := []string{"logging in with [REDACTED]"}; !slices.Equal(got, want) {
		t.Fatalf("log = %q, want %q", got, want)
	}
}

func TestLogsOfAServiceWithoutWorkloadHasNoLines(t *testing.T) {
	if got := readLog(t, fake.NewSimpleClientset(), &serving.Service{ProjectID: "proj", Name: "gone", YAML: testYAML}); len(got) != 0 {
		t.Fatalf("log = %q", got)
	}
}
