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
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/workloadlog"
	"github.com/loykin/piper/internal/workloadlog/logtest"
)

func readLog(t *testing.T, client kubernetes.Interface, nb *notebook.NotebookServer) []string {
	t.Helper()
	d, _ := newTestDriver(t, client, time.Hour)
	var lines []string
	if err := d.Logs(t.Context(), nb, "", false, func(l workloadlog.Line) error {
		lines = append(lines, l.Text)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return lines
}

// The server prints its start arguments, so its token must not reach the log,
// nor may the values of its env. They come from the workload: the driver that
// reads the log is not the one that started the server, as after a restart of
// Piper.
func TestNotebookLogHidesTokenAndEnv(t *testing.T) {
	withPrepare := testSpec("proj", "nb")
	withPrepare.Spec.Prepare = &notebook.NotebookPrepareSpec{Steps: []notebook.NotebookPrepareStep{
		{Type: notebook.PrepareStepCommand, Command: []string{"echo", "it's ready"}},
	}}
	for name, spec := range map[string]notebook.Notebook{"args": testSpec("proj", "nb"), "launch script": withPrepare} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			spec.Spec.Options.Env = []manifest.EnvVar{{Name: "PASSWORD", ValueFrom: &manifest.EnvVarSource{CredentialRef: &manifest.CredentialRef{Name: "c", Key: "k"}}}}
			cluster := fake.NewSimpleClientset()
			starter, _ := newTestDriver(t, cluster, time.Hour)
			starter.cfg.EnvResolver = func(context.Context, string, []manifest.EnvVar) ([]string, error) {
				return []string{"PASSWORD=hunter2-secret"}, nil
			}
			server, err := starter.Start(ctx, spec, &notebook.NotebookVolume{ID: "vol-1"}, "")
			if err != nil {
				t.Fatal(err)
			}
			workload := notebookWorkloadName("proj", "nb")
			sts, err := cluster.AppsV1().StatefulSets("nb-ns").Get(ctx, workload, metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			secret, err := cluster.CoreV1().Secrets("nb-ns").Get(ctx, envSecretName("proj", "nb"), metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			sts.TypeMeta = metav1.TypeMeta{Kind: "StatefulSet", APIVersion: "apps/v1"}
			secret.TypeMeta = metav1.TypeMeta{Kind: "Secret", APIVersion: "v1"}
			pod := corev1.Pod{TypeMeta: metav1.TypeMeta{Kind: "Pod", APIVersion: "v1"}, ObjectMeta: metav1.ObjectMeta{Namespace: "nb-ns", Name: workload + "-0", UID: "u1"}}
			client := logtest.Kube(t, map[string]any{
				"statefulsets/" + workload: sts, "secrets/" + secret.Name: secret, "pods/" + pod.Name: pod,
			}, "2026-12-27T00:00:01Z started with "+server.Token+"\n2026-12-27T00:00:02Z logging in with hunter2-secret\n")

			got := readLog(t, client, &notebook.NotebookServer{ProjectID: "proj", Name: "nb"})
			if want := []string{"started with [REDACTED]", "logging in with [REDACTED]"}; !slices.Equal(got, want) {
				t.Fatalf("log = %q, want %q", got, want)
			}
		})
	}
}

func TestLogsOfANotebookWithoutWorkloadHasNoLines(t *testing.T) {
	if got := readLog(t, fake.NewSimpleClientset(), &notebook.NotebookServer{ProjectID: "proj", Name: "gone"}); len(got) != 0 {
		t.Fatalf("log = %q", got)
	}
}
