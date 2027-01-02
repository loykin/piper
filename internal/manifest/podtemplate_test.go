package manifest

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"
	sigsyaml "sigs.k8s.io/yaml"
)

func podTemplate(t *testing.T, text string) PodTemplate {
	t.Helper()
	var s DriverK8sSpec
	if err := yaml.Unmarshal([]byte("pod_template:\n"+text), &s); err != nil {
		t.Fatal(err)
	}
	return s.PodTemplate
}

const defaultTemplate = `
  metadata: {labels: {team: ml, tier: batch}}
  spec:
    nodeSelector: {pool: gpu, zone: a}
    tolerations: [{key: gpu, operator: Exists}]
    affinity: {nodeAffinity: {}}
    serviceAccountName: runner
    imagePullSecrets: [{name: registry}]
    volumes: [{name: data, emptyDir: {}}, {name: shm, emptyDir: {medium: Memory}}]
    containers:
      - {name: step, image: a, env: [{name: A, value: "1"}, {name: B, value: "1"}], volumeMounts: [{name: data, mountPath: /data}]}
`

func TestMergePodTemplate(t *testing.T) {
	base := corev1.PodTemplateSpec(podTemplate(t, defaultTemplate))
	before := base.DeepCopy()
	got := MergePodTemplate(base, podTemplate(t, `
  metadata: {labels: {tier: gpu}}
  spec:
    nodeSelector: {zone: b}
    tolerations: [{key: gpu, operator: Exists}, {key: spot, operator: Exists}]
    affinity: {podAffinity: {}}
    imagePullSecrets: [{name: other}]
    volumes: [{name: data, persistentVolumeClaim: {claimName: c}}, {name: extra, emptyDir: {}}]
    containers:
      - {name: step, env: [{name: B, value: "2"}], volumeMounts: [{name: extra, mountPath: /extra}]}
      - {name: sidecar, image: s}
`))
	want := podTemplate(t, `
  metadata: {labels: {team: ml, tier: gpu}}
  spec:
    nodeSelector: {pool: gpu, zone: b}
    tolerations: [{key: gpu, operator: Exists}, {key: spot, operator: Exists}]
    affinity: {podAffinity: {}}
    serviceAccountName: runner
    imagePullSecrets: [{name: registry}, {name: other}]
    volumes: [{name: data, persistentVolumeClaim: {claimName: c}}, {name: shm, emptyDir: {medium: Memory}}, {name: extra, emptyDir: {}}]
    containers:
      - {name: step, image: a, env: [{name: A, value: "1"}, {name: B, value: "2"}], volumeMounts: [{name: data, mountPath: /data}, {name: extra, mountPath: /extra}]}
      - {name: sidecar, image: s}
`)
	if !reflect.DeepEqual(got, corev1.PodTemplateSpec(want)) {
		g, _ := sigsyaml.Marshal(got)
		w, _ := sigsyaml.Marshal(want)
		t.Errorf("got\n%s\nwant\n%s", g, w)
	}
	if !reflect.DeepEqual(base, *before) {
		t.Error("the default changed")
	}
	if got := MergePodTemplate(base, PodTemplate{}); !reflect.DeepEqual(got, base) {
		t.Errorf("nothing on top changed the default: %+v", got)
	}
}

// Written empty values drop a default, also after the step went to its
// launcher as JSON or was stored as YAML.
func TestEmptyValuesDropADefault(t *testing.T) {
	base := corev1.PodTemplateSpec(podTemplate(t, defaultTemplate))
	for name, text := range map[string]string{
		"empty": "\n  spec: {nodeSelector: {}, tolerations: [], affinity: {}, volumes: []}",
		"null":  "\n  spec: {nodeSelector: null, tolerations: null, affinity: null, volumes: null}",
	} {
		spec := DriverK8sSpec{Image: "i", PodTemplate: podTemplate(t, text)}
		raw, err := json.Marshal(spec)
		if err != nil {
			t.Fatal(err)
		}
		var viaJSON, viaYAML DriverK8sSpec
		if err := json.Unmarshal(raw, &viaJSON); err != nil {
			t.Fatal(err)
		}
		text, err := yaml.Marshal(spec)
		if err != nil {
			t.Fatal(err)
		}
		if err := yaml.Unmarshal(text, &viaYAML); err != nil {
			t.Fatal(err)
		}
		for via, s := range map[string]DriverK8sSpec{"direct": spec, "json": viaJSON, "yaml": viaYAML} {
			got := MergePodTemplate(base, s.PodTemplate).Spec
			if s.Image != "i" || len(got.NodeSelector)+len(got.Tolerations)+len(got.Volumes) != 0 || got.Affinity == nil || got.Affinity.NodeAffinity != nil {
				t.Errorf("%s via %s kept a default: %+v", name, via, got)
			}
			if len(got.Containers) != 1 || got.ServiceAccountName != "runner" {
				t.Errorf("%s via %s dropped what was not written: %+v", name, via, got)
			}
		}
	}
	// A spec without a template writes none.
	if raw, _ := json.Marshal(DriverK8sSpec{Image: "i"}); strings.Contains(string(raw), "pod_template") {
		t.Errorf("unwritten template encoded: %s", raw)
	}
}

func TestParseDefaultPodTemplate(t *testing.T) {
	parse := func(text string) error {
		var fields map[string]any
		if err := yaml.Unmarshal([]byte(text), &fields); err != nil {
			t.Fatal(err)
		}
		_, err := ParseDefaultPodTemplate(fields)
		return err
	}
	if err := parse("spec: {nodeSelector: {Pool: gpu}, tolerations: [{key: gpu}]}"); err != nil {
		t.Error(err)
	}
	for text, want := range map[string]string{
		"spec: {nodeSelectors: {a: b}}":                               "nodeSelectors",
		"spec: {containers: [{name: step}]}":                          "containers",
		"spec: {restartPolicy: Never}":                                "restartPolicy",
		"spec: {volumes: [{name: h, hostPath: {path: /}}]}":           "hostPath",
		"spec: {volumes: [{name: s, secret: {secretName: piper-x}}]}": "reserved",
	} {
		if err := parse(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s = %v, want %q", text, err, want)
		}
	}
}
