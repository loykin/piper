package serving

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/loykin/piper/internal/manifest"
)

func TestModelServiceValidateRejectsReservedNames(t *testing.T) {
	for _, name := range []string{"history", "predict"} {
		err := (ModelService{
			Metadata: manifest.ObjectMeta{Name: name},
			Spec: ModelServiceSpec{
				Model: ModelRef{FromUpload: "model"},
				Run:   ModelServiceRun{Command: []string{"serve"}, Port: 8080},
			},
		}).Validate()
		if err == nil || !strings.Contains(err.Error(), "reserved") {
			t.Fatalf("Validate(name=%q) error = %v, want reserved-name error", name, err)
		}
	}
}

func TestModelServiceValidateChecksThePodTemplate(t *testing.T) {
	k8s := &manifest.DriverK8sSpec{}
	k8s.PodTemplate.Spec.Volumes = []corev1.Volume{{Name: "host", VolumeSource: corev1.VolumeSource{
		HostPath: &corev1.HostPathVolumeSource{Path: "/"},
	}}}
	err := (ModelService{
		Metadata: manifest.ObjectMeta{Name: "svc"},
		Spec: ModelServiceSpec{
			Model:  ModelRef{FromUpload: "model"},
			Run:    ModelServiceRun{Command: []string{"serve"}, Port: 8080},
			Driver: manifest.DriverSpec{K8s: k8s},
		},
	}).Validate()
	if err == nil || !strings.Contains(err.Error(), "hostPath") {
		t.Fatalf("Validate = %v, want the hostPath volume refused", err)
	}
}
