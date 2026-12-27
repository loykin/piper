package k8sdriver

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/wait"

	k8smanifest "github.com/loykin/piper/internal/manifest/k8s"
	"github.com/loykin/piper/internal/serving"
)

// addressGoneLimit is how long Stop waits for a controller to clean up after a
// Service or its Ingress: until then the Service stays, held by a finalizer.
const addressGoneLimit = time.Minute

// objectMeta is what Piper sets on the Deployment, Service and Ingress of a
// service.
func (d *Driver) objectMeta(spec serving.ModelService) metav1.ObjectMeta {
	projectID, name := spec.Metadata.ProjectID, spec.Metadata.Name
	annotations := k8smanifest.WorkloadAnnotations(name)
	annotations[k8smanifest.AnnotationProjectID] = projectID
	return metav1.ObjectMeta{
		Name:        servingResourceName(projectID, name),
		Namespace:   spec.Spec.Driver.K8s.Namespace,
		Labels:      k8smanifest.WorkloadLabels(d.cfg.ClusterName, "serving", servingKey(projectID, name)),
		Annotations: annotations,
	}
}

// rejectPiperKeys refuses a label or annotation of a template that Piper sets.
func rejectPiperKeys(template, piper metav1.ObjectMeta) error {
	for _, key := range slices.Sorted(maps.Keys(piper.Labels)) {
		if _, ok := template.Labels[key]; ok {
			return fmt.Errorf("metadata.labels[%s] is set by Piper", key)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(piper.Annotations)) {
		if _, ok := template.Annotations[key]; ok {
			return fmt.Errorf("metadata.annotations[%s] is set by Piper", key)
		}
	}
	return nil
}

// withTemplateMeta adds a template's labels and annotations to Piper's.
func withTemplateMeta(piper, template metav1.ObjectMeta) metav1.ObjectMeta {
	out := *piper.DeepCopy()
	maps.Copy(out.Labels, template.Labels)
	maps.Copy(out.Annotations, template.Annotations)
	return out
}

func serviceObject(spec serving.ModelService, meta metav1.ObjectMeta) *corev1.Service {
	svc := &corev1.Service{ObjectMeta: meta}
	if t := spec.Spec.Driver.K8s.ServiceTemplate; t != nil {
		svc.ObjectMeta = withTemplateMeta(meta, t.ObjectMeta)
		svc.Spec = *t.Spec.DeepCopy()
	}
	svc.Spec.Selector = meta.Labels

	port := int32(spec.Spec.Run.Port)
	hasRunPort := slices.ContainsFunc(svc.Spec.Ports, func(p corev1.ServicePort) bool {
		return p.Port == port && (p.Protocol == "" || p.Protocol == corev1.ProtocolTCP)
	})
	if !hasRunPort {
		own := corev1.ServicePort{Port: port}
		if len(svc.Spec.Ports) > 0 {
			own.Name = "piper" // Kubernetes wants a name on each of several ports.
		}
		svc.Spec.Ports = append(svc.Spec.Ports, own)
	}
	for i := range svc.Spec.Ports {
		svc.Spec.Ports[i].TargetPort = intstr.FromInt32(port)
	}
	return svc
}

// ingressObject is owned by svc, so it ends with it.
func ingressObject(spec serving.ModelService, meta metav1.ObjectMeta, svc *corev1.Service) *networkingv1.Ingress {
	t := spec.Spec.Driver.K8s.IngressTemplate
	ingress := &networkingv1.Ingress{ObjectMeta: withTemplateMeta(meta, t.ObjectMeta), Spec: *t.Spec.DeepCopy()}
	blockDeletion := true
	ingress.OwnerReferences = []metav1.OwnerReference{{
		APIVersion: "v1", Kind: "Service", Name: svc.Name, UID: svc.UID, BlockOwnerDeletion: &blockDeletion,
	}}
	backend := networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{
		Name: meta.Name,
		Port: networkingv1.ServiceBackendPort{Number: int32(spec.Spec.Run.Port)},
	}}
	if len(ingress.Spec.Rules) == 0 {
		ingress.Spec.DefaultBackend = &backend
	}
	for i := range ingress.Spec.Rules {
		rule := &ingress.Spec.Rules[i]
		if rule.HTTP == nil || len(rule.HTTP.Paths) == 0 {
			prefix := networkingv1.PathTypePrefix
			rule.HTTP = &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{{Path: "/", PathType: &prefix}}}
		}
		for j := range rule.HTTP.Paths {
			rule.HTTP.Paths[j].Backend = backend
		}
	}
	return ingress
}

// removeAddress deletes the Service, and with it the Ingress it owns, and
// returns when both are gone: the next Deploy creates objects of the same names.
func (d *Driver) removeAddress(ctx context.Context, ns, name string) error {
	services := d.cfg.Client.CoreV1().Services(ns)
	// Foreground: the Service stays until what it owns is gone.
	foreground := metav1.DeletePropagationForeground
	err := services.Delete(ctx, name, metav1.DeleteOptions{PropagationPolicy: &foreground})
	if err != nil && !k8serrors.IsNotFound(err) {
		return fmt.Errorf("k8sdriver: delete service: %w", err)
	}
	err = wait.PollUntilContextTimeout(ctx, 200*time.Millisecond, addressGoneLimit, true, func(ctx context.Context) (bool, error) {
		_, err := services.Get(ctx, name, metav1.GetOptions{})
		if k8serrors.IsNotFound(err) {
			return true, nil
		}
		return false, err
	})
	if err != nil {
		return fmt.Errorf("k8sdriver: waiting for the deleted Service %s/%s to be gone: %w; stop the service again", ns, name, err)
	}
	return nil
}
