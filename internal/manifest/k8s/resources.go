package k8s

import (
	"fmt"
	"maps"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/loykin/piper/internal/manifest"
)

// SetResources puts driver.k8s.resources on the workload's container: each one
// written is its request and its limit. What the pod_template says of another
// resource stays.
func SetResources(c *corev1.Container, res manifest.ResourceSpec) error {
	requests, limits := maps.Clone(c.Resources.Requests), maps.Clone(c.Resources.Limits)
	for _, r := range []struct {
		field, value string
		name         corev1.ResourceName
	}{
		{"cpu", res.CPU, corev1.ResourceCPU},
		{"memory", res.Memory, corev1.ResourceMemory},
		{"gpu", res.GPU, "nvidia.com/gpu"},
	} {
		if r.value == "" {
			continue
		}
		quantity, err := resource.ParseQuantity(r.value)
		if err != nil {
			return fmt.Errorf("driver.k8s.resources.%s %q: %w", r.field, r.value, err)
		}
		if requests == nil {
			requests = corev1.ResourceList{}
		}
		if limits == nil {
			limits = corev1.ResourceList{}
		}
		requests[r.name], limits[r.name] = quantity, quantity
	}
	c.Resources.Requests, c.Resources.Limits = requests, limits
	return nil
}
