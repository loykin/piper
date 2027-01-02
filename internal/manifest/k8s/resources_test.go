package k8s

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/loykin/piper/internal/manifest"
)

func TestSetResources(t *testing.T) {
	template := corev1.ResourceRequirements{
		Requests: corev1.ResourceList{"cpu": resource.MustParse("1")},
		Limits:   corev1.ResourceList{"amd.com/gpu": resource.MustParse("1"), "memory": resource.MustParse("8Gi")},
	}
	c := corev1.Container{Resources: template}
	if err := SetResources(&c, manifest.ResourceSpec{CPU: "4", GPU: "2"}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[corev1.ResourceName][2]string{ // request, limit
		"cpu": {"4", "4"}, "nvidia.com/gpu": {"2", "2"}, "memory": {"0", "8Gi"}, "amd.com/gpu": {"0", "1"},
	} {
		request, limit := c.Resources.Requests[name], c.Resources.Limits[name]
		if request.String() != want[0] || limit.String() != want[1] {
			t.Errorf("%s: request %s, limit %s, want %v", name, &request, &limit, want)
		}
	}
	if len(template.Requests) != 1 || len(template.Limits) != 2 {
		t.Errorf("the template changed: %+v", template)
	}

	var plain corev1.Container
	if err := SetResources(&plain, manifest.ResourceSpec{}); err != nil || plain.Resources.Requests != nil || plain.Resources.Limits != nil {
		t.Errorf("nothing written: %+v, %v", plain.Resources, err)
	}
	err := SetResources(&plain, manifest.ResourceSpec{Memory: "much"})
	if err == nil || !strings.Contains(err.Error(), "driver.k8s.resources.memory") {
		t.Errorf("err = %v, want it to name the field", err)
	}
}
