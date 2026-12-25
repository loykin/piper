package k8sdriver

import (
	"context"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
)

// The New Notebook form writes CPU, memory and GPU into the pod_template and
// the environment into options.env.
func TestStartKeepsTemplateResourcesAndPassesEnv(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	d, _ := newTestDriver(t, client, time.Second)
	d.cfg.EnvResolver = func(_ context.Context, _ string, env []manifest.EnvVar) ([]string, error) {
		return []string{env[0].Name + "=s3cret"}, nil
	}
	spec := testSpec("proj", "nb")
	spec.Spec.Driver.K8s.Resources = manifest.ResourceSpec{}
	spec.Spec.Driver.K8s.PodTemplate.Spec.Containers = []corev1.Container{{Name: "notebook", Resources: corev1.ResourceRequirements{
		Limits: corev1.ResourceList{"nvidia.com/gpu": resource.MustParse("1")},
	}}}
	spec.Spec.Options.Env = []manifest.EnvVar{
		{Name: "PLAIN", Value: "v"},
		{Name: "TOKEN", ValueFrom: &manifest.EnvVarSource{CredentialRef: &manifest.CredentialRef{Name: "c", Key: "k"}}},
	}
	if _, err := d.Start(ctx, spec, &notebook.NotebookVolume{ID: "vol-1", WorkDir: notebook.ContainerWorkDir}, ""); err != nil {
		t.Fatalf("Start: %v", err)
	}
	sts, err := client.AppsV1().StatefulSets("nb-ns").Get(ctx, notebookWorkloadName("proj", "nb"), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c := sts.Spec.Template.Spec.Containers[0]
	if gpu := c.Resources.Limits["nvidia.com/gpu"]; gpu.Value() != 1 {
		t.Fatalf("resources = %+v, want the template's GPU", c.Resources)
	}
	secretName := envSecretName("proj", "nb")
	if len(c.Env) != 2 || c.Env[0].Value != "v" || c.Env[1].ValueFrom.SecretKeyRef.Name != secretName {
		t.Fatalf("env = %+v", c.Env)
	}
	if err := d.Remove(ctx, &notebook.NotebookServer{ProjectID: "proj", Name: "nb"}); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := client.CoreV1().Secrets("nb-ns").Get(ctx, secretName, metav1.GetOptions{}); !k8serrors.IsNotFound(err) {
		t.Fatalf("env Secret after Remove: err = %v, want NotFound", err)
	}
}
