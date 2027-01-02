package k8sdriver

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/manifest"
	k8smanifest "github.com/loykin/piper/internal/manifest/k8s"
)

func TestDeployStartsFromPodTemplate(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, _ := newTestDriver(t, client, time.Second)
	class := "nvidia"
	limits := corev1.ResourceList{"example.com/fpga": resource.MustParse("1")}
	spec := testSpec("proj", "svc")
	tpl := &spec.Driver.K8s.PodTemplate
	tpl.Labels = map[string]string{"team": "ml", k8smanifest.LabelWorkloadID: "someone-else"}
	tpl.Spec.RuntimeClassName = &class
	tpl.Spec.NodeSelector = map[string]string{"gpu": "yes"}
	tpl.Spec.Volumes = []corev1.Volume{{Name: "shm"}}
	tpl.Spec.Containers = []corev1.Container{
		{Name: "sidecar", Image: "proxy:1"},
		{Name: "serving", Image: "ignored", Resources: corev1.ResourceRequirements{Limits: limits},
			VolumeMounts: []corev1.VolumeMount{{Name: "shm", MountPath: "/dev/shm"}}},
	}
	if _, err := d.Deploy(context.Background(), spec, nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	dep, err := client.AppsV1().Deployments("svc-ns").Get(context.Background(), "proj--svc", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pod := dep.Spec.Template
	if pod.Spec.RuntimeClassName == nil || *pod.Spec.RuntimeClassName != "nvidia" || pod.Spec.NodeSelector["gpu"] != "yes" || pod.Labels["team"] != "ml" {
		t.Fatalf("pod_template fields lost: %+v", pod)
	}
	for k, v := range dep.Spec.Selector.MatchLabels {
		if pod.Labels[k] != v {
			t.Fatalf("label %s = %q, want the selector's %q", k, pod.Labels[k], v)
		}
	}
	if len(pod.Spec.Containers) != 2 {
		t.Fatalf("containers = %+v, want the sidecar and one serving container", pod.Spec.Containers)
	}
	c := pod.Spec.Containers[1]
	if c.Image != "model-server:latest" || c.Command[0] != "serve" || c.StartupProbe == nil {
		t.Fatalf("serving container = %+v", c)
	}
	if _, ok := c.Resources.Limits["example.com/fpga"]; !ok {
		t.Fatalf("resources of the template lost: %+v", c.Resources)
	}
	if len(c.VolumeMounts) != 2 || c.VolumeMounts[0].Name != "shm" {
		t.Fatalf("mounts = %+v", c.VolumeMounts)
	}
}

func TestDeployPassesOptionsEnv(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, _ := newTestDriver(t, client, time.Second)
	d.cfg.EnvResolver = func(_ context.Context, projectID string, env []manifest.EnvVar) ([]string, error) {
		return []string{env[0].Name + "=s3cret-" + projectID}, nil
	}
	spec := testSpec("proj", "svc")
	spec.Command = []string{"serve", "--model=$PIPER_MODEL_DIR", "--name=$MODEL_NAME", "--port=$PIPER_SERVICE_PORT", "--key=$API_KEY"}
	spec.Options.Env = []manifest.EnvVar{
		{Name: "MODEL_NAME", Value: "iris"},
		{Name: "API_KEY", ValueFrom: &manifest.EnvVarSource{CredentialRef: &manifest.CredentialRef{Name: "c", Key: "k"}}},
	}
	spec.Prepare = [][]string{{"login", "$API_KEY"}}
	if _, err := d.Deploy(context.Background(), spec, nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	dep, _ := client.AppsV1().Deployments("svc-ns").Get(context.Background(), "proj--svc", metav1.GetOptions{})
	c := dep.Spec.Template.Spec.Containers[0]
	// The kubelet replaces $(API_KEY). It stands in the parameters of the script and not
	// in the script, where a quote in the value would be read as shell.
	if !slices.Equal(c.Command, []string{"sh"}) || c.Args[0] != "-c" || strings.Contains(c.Args[1], "$(") {
		t.Fatalf("command = %q, args = %q", c.Command, c.Args)
	}
	if want := []string{"sh", "login", "$(API_KEY)", "serve", "--model=/piper/model", "--name=iris", "--port=8080", "--key=$(API_KEY)"}; !slices.Equal(c.Args[2:], want) {
		t.Fatalf("parameters = %q, want %q", c.Args[2:], want)
	}
	secretName := d.accessSecretName("proj", "svc")
	last := c.Env[len(c.Env)-1]
	if last.Name != "API_KEY" || last.ValueFrom.SecretKeyRef.Name != secretName {
		t.Fatalf("API_KEY = %+v, want a reference to %s", last, secretName)
	}
	if raw, _ := json.Marshal(dep); strings.Contains(string(raw), "s3cret-proj") {
		t.Fatal("the Deployment holds the credential value")
	}
	values, err := k8smanifest.SecretEnvValues(context.Background(), client, "svc-ns", secretName)
	if err != nil || !slices.Equal(values, []string{"s3cret-proj"}) {
		t.Fatalf("values to redact = %q, %v", values, err)
	}
	// The access file stays the init container's alone.
	for _, v := range dep.Spec.Template.Spec.Volumes {
		if v.Secret != nil && (len(v.Secret.Items) != 1 || v.Secret.Items[0].Key != accessFileKey) {
			t.Fatalf("access volume = %+v, want only %s", v.Secret, accessFileKey)
		}
	}
}

// The server's default reaches a workload without a template, and one with a
// template changes only what it says.
func TestDeployStartsFromTheServersDefault(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, _ := newTestDriver(t, client, time.Second)
	d.cfg.PodTemplate.Spec.NodeSelector = map[string]string{"pool": "piper", "zone": "a"}
	plain, own := testSpec("proj", "plain"), testSpec("proj", "own")
	own.Driver.K8s.PodTemplate.Spec.NodeSelector = map[string]string{"zone": "b"}
	for name, spec := range map[string]folderserver.Spec{"a": plain, "b": own} {
		if _, err := d.Deploy(context.Background(), spec, nil); err != nil {
			t.Fatal(err)
		}
		dep, err := client.AppsV1().Deployments("svc-ns").Get(context.Background(), "proj--"+spec.Name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got := dep.Spec.Template.Spec.NodeSelector; got["pool"] != "piper" || got["zone"] != name {
			t.Errorf("%s: nodeSelector = %v", spec.Name, got)
		}
	}
}

// A GPU asked for in resources reaches the pod, and resources change nothing
// that the template asks for under another name.
func TestDeploySetsTheWrittenResources(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, _ := newTestDriver(t, client, time.Second)
	gpu, amd := testSpec("proj", "gpu"), testSpec("proj", "amd")
	gpu.Driver.K8s.Resources = manifest.ResourceSpec{GPU: "1"}
	amd.Driver.K8s.Resources = manifest.ResourceSpec{CPU: "4"}
	amd.Driver.K8s.PodTemplate.Spec.Containers = []corev1.Container{{Name: "serving", Resources: corev1.ResourceRequirements{
		Limits: corev1.ResourceList{"amd.com/gpu": resource.MustParse("1")},
	}}}
	for want, spec := range map[string]folderserver.Spec{"nvidia.com/gpu=1": gpu, "amd.com/gpu=1 cpu=4": amd} {
		if _, err := d.Deploy(context.Background(), spec, nil); err != nil {
			t.Fatal(err)
		}
		dep, err := client.AppsV1().Deployments("svc-ns").Get(context.Background(), "proj--"+spec.Name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for name, q := range dep.Spec.Template.Spec.Containers[0].Resources.Limits {
			got = append(got, string(name)+"="+q.String())
		}
		slices.Sort(got)
		if strings.Join(got, " ") != want {
			t.Errorf("%s: limits = %v, want %s", spec.Name, got, want)
		}
	}

	// One that is no quantity is refused before anything is made.
	wrong := testSpec("proj", "wrong")
	wrong.Driver.K8s.Resources = manifest.ResourceSpec{GPU: "one"}
	if _, err := d.Deploy(context.Background(), wrong, nil); err == nil || !strings.Contains(err.Error(), "resources.gpu") {
		t.Errorf("err = %v, want it to name the field", err)
	}
	if _, err := client.CoreV1().Secrets("svc-ns").Get(context.Background(), d.accessSecretName("proj", "wrong"), metav1.GetOptions{}); !k8serrors.IsNotFound(err) {
		t.Errorf("access Secret of a refused service: err = %v, want NotFound", err)
	}
}
