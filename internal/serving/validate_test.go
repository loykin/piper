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
	k8s := &manifest.ServiceK8sSpec{DriverK8sSpec: manifest.DriverK8sSpec{}}
	k8s.PodTemplate.Spec.Volumes = []corev1.Volume{{Name: "host", VolumeSource: corev1.VolumeSource{
		HostPath: &corev1.HostPathVolumeSource{Path: "/"},
	}}}
	err := (ModelService{
		Metadata: manifest.ObjectMeta{Name: "svc"},
		Spec: ModelServiceSpec{
			Model:  ModelRef{FromUpload: "model"},
			Run:    ModelServiceRun{Command: []string{"serve"}, Port: 8080},
			Driver: manifest.ServiceDriverSpec{K8s: k8s},
		},
	}).Validate()
	if err == nil || !strings.Contains(err.Error(), "hostPath") {
		t.Fatalf("Validate = %v, want the hostPath volume refused", err)
	}
}

func TestModelServicePortMayBeLeftOut(t *testing.T) {
	for port, valid := range map[int]bool{0: true, 1: true, 65535: true, -1: false, 65536: false} {
		svc := ModelService{
			Metadata: manifest.ObjectMeta{Name: "svc"},
			Spec: ModelServiceSpec{
				Model: ModelRef{FromUpload: "model"},
				Run:   ModelServiceRun{Command: []string{"serve"}, Port: port},
			},
		}
		if err := svc.Validate(); (err == nil) != valid {
			t.Errorf("port %d: %v", port, err)
		}
	}
}
