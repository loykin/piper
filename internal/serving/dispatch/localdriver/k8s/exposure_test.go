package k8sdriver

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/serving"
)

const plainYAML = `
apiVersion: piper/v1
kind: ModelService
metadata: {name: svc}
spec:
  model: {from_upload: m}
  run: {command: [serve], port: 8080}
  driver:
    k8s:
      image: model-server:latest
      namespace: svc-ns
`

const exposedYAML = plainYAML + `
      service_template:
        spec: {type: LoadBalancer}
      ingress_template:
        spec:
          rules: [{host: price.example.com}]
`

func parseSpec(t *testing.T, text string) serving.ModelService {
	t.Helper()
	spec, err := serving.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	spec.Metadata.ProjectID = "proj"
	return *spec
}

func deploy(t *testing.T, d *Driver, text string) *serving.Service {
	t.Helper()
	spec := parseSpec(t, text)
	if err := d.ValidateSpec(spec); err != nil {
		t.Fatal(err)
	}
	svc, err := d.Deploy(context.Background(), spec, fetchModel("", "k"), text)
	if err != nil {
		t.Fatal(err)
	}
	if svc.YAML != text {
		t.Fatal("Deploy changed the YAML to store")
	}
	return svc
}

func getService(t *testing.T, client *fake.Clientset) *corev1.Service {
	t.Helper()
	svc, err := client.CoreV1().Services("svc-ns").Get(context.Background(), "proj--svc", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func getIngress(t *testing.T, client *fake.Clientset) *networkingv1.Ingress {
	t.Helper()
	ingress, err := client.NetworkingV1().Ingresses("svc-ns").Get(context.Background(), "proj--svc", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return ingress
}

func ingressCalls(client *fake.Clientset) int {
	n := 0
	for _, a := range client.Actions() {
		if a.GetResource().Resource == "ingresses" {
			n++
		}
	}
	return n
}

func TestServiceWithoutTemplates(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, _ := newTestDriver(t, client, time.Hour)
	svc := deploy(t, d, plainYAML)
	got := getService(t, client)
	want := corev1.ServiceSpec{
		Selector: d.objectMeta(parseSpec(t, plainYAML)).Labels,
		Ports:    []corev1.ServicePort{{Port: 8080, TargetPort: intstr.FromInt32(8080)}},
	}
	if !reflect.DeepEqual(got.Spec, want) {
		t.Fatalf("spec = %+v, want %+v", got.Spec, want)
	}
	if err := d.Stop(context.Background(), svc); err != nil {
		t.Fatal(err)
	}
	if n := ingressCalls(client); n != 0 {
		t.Fatalf("%d calls about Ingresses for a service that has none", n)
	}
}

func TestServiceTemplate(t *testing.T) {
	for name, tc := range map[string]struct {
		ports string
		want  []corev1.ServicePort
	}{
		"no ports": {"", []corev1.ServicePort{{Port: 8080}}},
		"run.port with a nodePort": {"ports: [{port: 8080, nodePort: 30080}]",
			[]corev1.ServicePort{{Port: 8080, NodePort: 30080}}},
		"another port": {"ports: [{name: http, port: 80}]",
			[]corev1.ServicePort{{Name: "http", Port: 80}, {Name: "piper", Port: 8080}}},
		"run.port over UDP": {"ports: [{name: u, port: 8080, protocol: UDP}]",
			[]corev1.ServicePort{{Name: "u", Port: 8080, Protocol: corev1.ProtocolUDP}, {Name: "piper", Port: 8080}}},
	} {
		t.Run(name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			d, _ := newTestDriver(t, client, time.Hour)
			deploy(t, d, plainYAML+`
      service_template:
        metadata:
          labels: {team: ml}
          annotations: {metallb.universe.tf/loadBalancerIPs: 10.0.0.20}
        spec:
          type: LoadBalancer
          externalTrafficPolicy: Local
          `+tc.ports+"\n")
			got := getService(t, client)
			piper := d.objectMeta(parseSpec(t, plainYAML))
			if got.Spec.Type != corev1.ServiceTypeLoadBalancer || got.Spec.ExternalTrafficPolicy != corev1.ServiceExternalTrafficPolicyLocal {
				t.Fatalf("template spec lost: %+v", got.Spec)
			}
			if !reflect.DeepEqual(got.Spec.Selector, piper.Labels) {
				t.Fatalf("selector = %v, want %v", got.Spec.Selector, piper.Labels)
			}
			if got.Labels["team"] != "ml" || got.Annotations["metallb.universe.tf/loadBalancerIPs"] != "10.0.0.20" {
				t.Fatalf("template metadata lost: %+v", got.ObjectMeta)
			}
			for k, v := range piper.Labels {
				if got.Labels[k] != v {
					t.Fatalf("label %s = %q, want %q", k, got.Labels[k], v)
				}
			}
			for i := range tc.want {
				tc.want[i].TargetPort = intstr.FromInt32(8080)
			}
			if !reflect.DeepEqual(got.Spec.Ports, tc.want) {
				t.Fatalf("ports = %+v, want %+v", got.Spec.Ports, tc.want)
			}
		})
	}
}

func TestIngressTemplate(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, _ := newTestDriver(t, client, time.Hour)
	deploy(t, d, plainYAML+`
      ingress_template:
        metadata:
          annotations: {cert-manager.io/cluster-issuer: letsencrypt}
        spec:
          ingressClassName: nginx
          tls: [{hosts: [a.example.com], secretName: price-tls}]
          rules:
            - host: a.example.com
            - host: b.example.com
              http: {paths: [{path: /v1, pathType: Exact}, {path: /v2, pathType: Prefix}]}
`)
	got := getIngress(t, client)
	if *got.Spec.IngressClassName != "nginx" || got.Spec.TLS[0].SecretName != "price-tls" || got.Annotations["cert-manager.io/cluster-issuer"] != "letsencrypt" {
		t.Fatalf("template lost: %+v", got)
	}
	backend := networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{
		Name: getService(t, client).Name, Port: networkingv1.ServiceBackendPort{Number: 8080},
	}}
	prefix, exact := networkingv1.PathTypePrefix, networkingv1.PathTypeExact
	want := [][]networkingv1.HTTPIngressPath{
		{{Path: "/", PathType: &prefix, Backend: backend}},
		{{Path: "/v1", PathType: &exact, Backend: backend}, {Path: "/v2", PathType: &prefix, Backend: backend}},
	}
	for i, paths := range want {
		if !reflect.DeepEqual(got.Spec.Rules[i].HTTP.Paths, paths) {
			t.Fatalf("rule %d paths = %+v, want %+v", i, got.Spec.Rules[i].HTTP.Paths, paths)
		}
	}
	if got.Spec.DefaultBackend != nil {
		t.Fatalf("default backend beside rules: %+v", got.Spec.DefaultBackend)
	}

	client = fake.NewSimpleClientset()
	d, _ = newTestDriver(t, client, time.Hour)
	deploy(t, d, plainYAML+"\n      ingress_template: {}\n")
	if got := getIngress(t, client).Spec.DefaultBackend; got == nil || !reflect.DeepEqual(*got, backend) {
		t.Fatalf("default backend = %+v, want %+v", got, backend)
	}
}

func TestValidateSpecRefusesPipersKeysInTemplates(t *testing.T) {
	d, _ := newTestDriver(t, fake.NewSimpleClientset(), time.Hour)
	for _, template := range []string{"service_template", "ingress_template"} {
		for _, key := range []string{"labels: {app.kubernetes.io/managed-by: me}", "annotations: {piper.io/project-id: other}"} {
			err := d.ValidateSpec(parseSpec(t, plainYAML+"\n      "+template+": {metadata: {"+key+"}}\n"))
			field, rest, _ := strings.Cut(key, ": {")
			name, _, _ := strings.Cut(rest, ":")
			if err == nil || !strings.Contains(err.Error(), template) || !strings.Contains(err.Error(), field+"["+name+"]") {
				t.Errorf("%s with %s: err = %v, want one naming the key", template, key, err)
			}
		}
	}
}

// The reason must stay: with a Deployment, Observe would report the service.
// And the service must still be removable, though Deploy recorded nothing.
func TestDeployRefusedByTheCluster(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	d, reports := newTestDriver(t, client, time.Hour)
	client.PrependReactor("create", "ingresses", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, k8serrors.NewForbidden(schema.GroupResource{Group: "networking.k8s.io", Resource: "ingresses"}, "proj--svc", nil)
	})
	if _, err := d.Deploy(ctx, parseSpec(t, exposedYAML), fetchModel("", "k"), exposedYAML); err == nil || !strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("Deploy = %v, want the cluster's forbidden", err)
	}
	d.observeOnce(ctx)
	if len(reports) != 0 {
		t.Fatalf("Observe reported %+v over the failure", <-reports)
	}
	if err := d.Stop(ctx, &serving.Service{ProjectID: "proj", Name: "svc", YAML: exposedYAML}); err != nil {
		t.Fatal(err)
	}
	if list, _ := client.CoreV1().Services("svc-ns").List(ctx, metav1.ListOptions{}); len(list.Items) != 0 {
		t.Fatalf("Stop left %+v", list.Items)
	}
}

// holdDeleted makes a delete return while the Service stays, as a finalizer
// does, its own or that of the Ingress it owns, until release passes. Zero
// holds it for good.
func holdDeleted(client *fake.Clientset, release time.Duration) {
	client.PrependReactor("delete", "services", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if release > 0 {
			time.AfterFunc(release, func() {
				_ = client.Tracker().Delete(a.GetResource(), a.GetNamespace(), a.(k8stesting.DeleteAction).GetName())
			})
		}
		return true, nil, nil
	})
}

func TestStopWaitsForTheAddressToBeGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		client := fake.NewSimpleClientset()
		d, reports := newTestDriver(t, client, time.Hour)
		svc := deploy(t, d, plainYAML)
		setReady(t, client)
		holdDeleted(client, 20*time.Second)

		done := make(chan error, 1)
		go func() { done <- d.Stop(ctx, svc) }()
		time.Sleep(10 * time.Second)
		// Observe is not held up, and the service is not over yet.
		d.observeOnce(ctx)
		if r := <-reports; r.status != serving.StatusRunning || len(reports) != 0 || len(done) != 0 {
			t.Fatalf("while waiting: report %+v, %d more, stop returned %t", r, len(reports), len(done) != 0)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if r := <-reports; r.status != serving.StatusStopped {
			t.Fatalf("report = %+v, want stopped", r)
		}
		deploy(t, d, plainYAML)
	})
}

func TestStopFailsWhenTheAddressStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		client := fake.NewSimpleClientset()
		d, reports := newTestDriver(t, client, time.Hour)
		svc := deploy(t, d, plainYAML)
		holdDeleted(client, 0)

		start := time.Now()
		err := d.Stop(ctx, svc)
		if err == nil || !strings.Contains(err.Error(), "Service svc-ns/proj--svc") {
			t.Fatalf("Stop = %v, want an error naming the Service", err)
		}
		if took := time.Since(start); took != time.Minute {
			t.Fatalf("Stop gave up after %s, want a minute", took)
		}
		if len(reports) != 0 {
			t.Fatalf("a failed Stop reported %+v", <-reports)
		}
		if _, err := client.AppsV1().Deployments("svc-ns").Get(ctx, "proj--svc", metav1.GetOptions{}); err != nil {
			t.Fatalf("the Deployment is gone: %v", err)
		}
	})
}

// Kubernetes deletes the Ingress with the Service that owns it, so Piper needs
// no permission to delete one. The fake client has no garbage collector: this
// checks what Piper asks for.
func TestTheServiceOwnsItsIngress(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	client.PrependReactor("create", "services", func(a k8stesting.Action) (bool, runtime.Object, error) {
		a.(k8stesting.CreateAction).GetObject().(*corev1.Service).UID = "svc-uid"
		return false, nil, nil
	})
	d, _ := newTestDriver(t, client, time.Hour)
	svc := deploy(t, d, exposedYAML)
	owners := getIngress(t, client).OwnerReferences
	if len(owners) != 1 || owners[0].Kind != "Service" || owners[0].Name != "proj--svc" || owners[0].UID != "svc-uid" ||
		owners[0].BlockOwnerDeletion == nil || !*owners[0].BlockOwnerDeletion {
		t.Fatalf("owners = %+v, want the Service, blocking its deletion", owners)
	}
	if err := d.Stop(ctx, svc); err != nil {
		t.Fatal(err)
	}
	for _, a := range client.Actions() {
		if del, ok := a.(k8stesting.DeleteActionImpl); ok && a.GetResource().Resource == "services" {
			if policy := del.DeleteOptions.PropagationPolicy; policy == nil || *policy != metav1.DeletePropagationForeground {
				t.Fatalf("Service deleted with %v, want foreground", policy)
			}
		}
		if a.GetResource().Resource == "ingresses" && a.GetVerb() != "create" && a.GetVerb() != "get" {
			t.Fatalf("Piper asked to %s an Ingress", a.GetVerb())
		}
	}
}

func TestStopDoesNotDelayWhenNothingHoldsTheAddress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d, _ := newTestDriver(t, fake.NewSimpleClientset(), time.Hour)
		svc := deploy(t, d, exposedYAML)
		start := time.Now()
		if err := d.Stop(context.Background(), svc); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took != 0 {
			t.Fatalf("Stop slept %s", took)
		}
	})
}

// Without run.port every object and the program agree on the default.
func TestDeployWithoutAPort(t *testing.T) {
	client := fake.NewSimpleClientset()
	d, _ := newTestDriver(t, client, time.Hour)
	spec := testSpec("proj", "svc")
	spec.Spec.Run.Port = 0
	spec.Spec.Driver.K8s.IngressTemplate = &manifest.IngressTemplate{}
	svc, err := d.Deploy(t.Context(), spec, fetchModel("run", "key"), "")
	if err != nil {
		t.Fatal(err)
	}
	deployments, err := client.AppsV1().Deployments("svc-ns").List(t.Context(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c := deployments.Items[0].Spec.Template.Spec.Containers[0]
	if c.Ports[0].ContainerPort != 8000 || c.StartupProbe.TCPSocket.Port.IntValue() != 8000 || !slices.Contains(c.Env, corev1.EnvVar{Name: "PIPER_SERVICE_PORT", Value: "8000"}) {
		t.Fatalf("container = %+v", c)
	}
	ingresses, err := client.NetworkingV1().Ingresses("svc-ns").List(t.Context(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := ingresses.Items[0].Spec.DefaultBackend.Service.Port.Number; got != 8000 {
		t.Fatalf("ingress port = %d", got)
	}
	if got := getService(t, client).Spec.Ports[0]; got.Port != 8000 || !strings.HasSuffix(svc.Endpoint, ":8000") {
		t.Fatalf("service port = %+v, endpoint %s", got, svc.Endpoint)
	}
}
