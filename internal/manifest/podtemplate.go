package manifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"
	sigsyaml "sigs.k8s.io/yaml"
)

// PodTemplate is a pod_template as a manifest writes it. Its YAML and JSON keep
// the written empty values, which say to drop a default. A step reaches its
// launcher as JSON.
type PodTemplate corev1.PodTemplateSpec

// IsZero reports whether nothing is written.
func (t PodTemplate) IsZero() bool { return reflect.ValueOf(t).IsZero() }

func (t PodTemplate) MarshalYAML() (any, error) { return podTemplateFields(corev1.PodTemplateSpec(t)) }

func (t PodTemplate) MarshalJSON() ([]byte, error) {
	fields, err := podTemplateFields(corev1.PodTemplateSpec(t))
	if err != nil {
		return nil, err
	}
	return json.Marshal(fields)
}

// MergePodTemplate returns base with what over says on top; neither changes.
//
// Labels, annotations and nodeSelector merge by key, tolerations add up, and
// volumes, containers and imagePullSecrets merge by name (a container by
// field, its env by name and its mounts by path). Any other field of over
// replaces base's whole, when it is written. An empty value is written too:
// `nodeSelector: {}` drops base's.
func MergePodTemplate(base corev1.PodTemplateSpec, written PodTemplate) corev1.PodTemplateSpec {
	base = *base.DeepCopy()
	over := *(*corev1.PodTemplateSpec)(&written).DeepCopy()
	out := over
	out.Labels = mergeMap(base.Labels, over.Labels)
	out.Annotations = mergeMap(base.Annotations, over.Annotations)
	fillZero(&out.Spec, base.Spec)
	out.Spec.NodeSelector = mergeMap(base.Spec.NodeSelector, over.Spec.NodeSelector)
	out.Spec.Tolerations = mergeTolerations(base.Spec.Tolerations, over.Spec.Tolerations)
	out.Spec.Volumes = mergeList(base.Spec.Volumes, over.Spec.Volumes, func(v corev1.Volume) string { return v.Name }, nil)
	out.Spec.ImagePullSecrets = mergeList(base.Spec.ImagePullSecrets, over.Spec.ImagePullSecrets, func(r corev1.LocalObjectReference) string { return r.Name }, nil)
	container := func(c corev1.Container) string { return c.Name }
	out.Spec.InitContainers = mergeList(base.Spec.InitContainers, over.Spec.InitContainers, container, mergeContainer)
	out.Spec.Containers = mergeList(base.Spec.Containers, over.Spec.Containers, container, mergeContainer)
	return out
}

func mergeContainer(base, over corev1.Container) corev1.Container {
	out := over
	fillZero(&out, base)
	out.Env = mergeList(base.Env, over.Env, func(e corev1.EnvVar) string { return e.Name }, nil)
	out.VolumeMounts = mergeList(base.VolumeMounts, over.VolumeMounts, func(m corev1.VolumeMount) string { return m.MountPath }, nil)
	return out
}

// fillZero sets the fields dst leaves unwritten to base's. An empty map, list
// or object is written.
func fillZero[T any](dst *T, base T) {
	d, b := reflect.ValueOf(dst).Elem(), reflect.ValueOf(base)
	for i := range d.NumField() {
		if d.Field(i).IsZero() {
			d.Field(i).Set(b.Field(i))
		}
	}
}

// mergeMap merges by key; an empty map that is written stays empty.
func mergeMap(base, over map[string]string) map[string]string {
	if over == nil {
		return base
	}
	if len(over) == 0 || base == nil {
		return over
	}
	maps.Copy(base, over)
	return base
}

func mergeTolerations(base, over []corev1.Toleration) []corev1.Toleration {
	if over != nil && len(over) == 0 {
		return over
	}
	for _, t := range over {
		if !slices.ContainsFunc(base, func(b corev1.Toleration) bool { return reflect.DeepEqual(b, t) }) {
			base = append(base, t)
		}
	}
	return base
}

// mergeList puts over's items in place of base's with the same key, joined by
// merge when there is one, and adds the others after them. An empty list that
// is written stays empty.
func mergeList[T any](base, over []T, key func(T) string, merge func(base, over T) T) []T {
	if over != nil && len(over) == 0 {
		return over
	}
	for _, item := range over {
		i := slices.IndexFunc(base, func(b T) bool { return key(b) == key(item) })
		switch {
		case i < 0:
			base = append(base, item)
		case merge != nil:
			base[i] = merge(base[i], item)
		default:
			base[i] = item
		}
	}
	return base
}

// ParseDefaultPodTemplate reads a server's default pod_template, strictly.
func ParseDefaultPodTemplate(fields map[string]any) (corev1.PodTemplateSpec, error) {
	var tpl corev1.PodTemplateSpec
	if len(fields) == 0 {
		return tpl, nil
	}
	raw, err := sigsyaml.Marshal(fields)
	if err != nil {
		return tpl, err
	}
	if err := sigsyaml.UnmarshalStrict(raw, &tpl); err != nil {
		return tpl, err
	}
	return tpl, ValidateDefaultPodTemplate(tpl)
}

// ValidateDefaultPodTemplate checks a server's default pod_template. It says
// where and how pods run, not what: a container in it would be the workload's
// in one kind of pod and a sidecar in the others.
func ValidateDefaultPodTemplate(tpl corev1.PodTemplateSpec) error {
	if len(tpl.Spec.Containers)+len(tpl.Spec.InitContainers) > 0 {
		return errors.New("containers and initContainers belong in a workload's own driver.k8s.pod_template")
	}
	if tpl.Spec.RestartPolicy != "" {
		return errors.New("restartPolicy is set by Piper for each kind of pod")
	}
	return (&DriverK8sSpec{PodTemplate: PodTemplate(tpl)}).Validate()
}

// UnmarshalYAML reads a null of the pod's spec as an empty value, so that
// `nodeSelector: null` drops a default like `nodeSelector: {}`.
func (t *PodTemplate) UnmarshalYAML(node *yaml.Node) error {
	var fields map[string]any
	if err := node.Decode(&fields); err != nil {
		return err
	}
	if spec, ok := fields["spec"].(map[string]any); ok {
		for name, f := range podSpecFields(t.Spec) {
			if v, written := spec[name]; !written || v != nil {
				continue
			}
			switch {
			case name == "containers": // what an unwritten list is encoded as
			case f.Kind() == reflect.Slice:
				spec[name] = []any{}
			case f.Kind() == reflect.Map, f.Kind() == reflect.Pointer && f.Type().Elem().Kind() == reflect.Struct:
				spec[name] = map[string]any{}
			}
		}
	}
	raw, err := sigsyaml.Marshal(fields)
	if err != nil {
		return err
	}
	return sigsyaml.Unmarshal(raw, (*corev1.PodTemplateSpec)(t))
}

// podTemplateFields is tpl as generic values. It keeps the empty maps and lists that the Kubernetes types leave out.
func podTemplateFields(tpl corev1.PodTemplateSpec) (any, error) {
	out, err := plainYAML(&tpl)
	if err != nil {
		return nil, err
	}
	fields, ok := out.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("pod_template encodes as %T", out)
	}
	spec, ok := fields["spec"].(map[string]any)
	if !ok {
		spec = map[string]any{}
		fields["spec"] = spec
	}
	for name, f := range podSpecFields(tpl.Spec) {
		switch {
		case (f.Kind() != reflect.Map && f.Kind() != reflect.Slice) || f.Len() > 0:
		case f.IsNil():
			delete(spec, name)
		case f.Kind() == reflect.Map:
			spec[name] = map[string]any{}
		default:
			spec[name] = []any{}
		}
	}
	return fields, nil
}

func podSpecFields(spec corev1.PodSpec) map[string]reflect.Value {
	out := map[string]reflect.Value{}
	v := reflect.ValueOf(spec)
	for i := range v.NumField() {
		name, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("json"), ",")
		out[name] = v.Field(i)
	}
	return out
}
