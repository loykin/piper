package manifest

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	sigsyaml "sigs.k8s.io/yaml"
)

// DriverSpec describes where and how to run a pipeline step or a model
// service. "What to run" (command, port, etc.) belongs in each domain's Run
// block.
type DriverSpec struct {
	Placement PlacementSpec      `yaml:"placement,omitempty" json:"placement,omitempty"`
	K8s       *DriverK8sSpec     `yaml:"k8s,omitempty"       json:"k8s,omitempty"`
	Docker    *DriverDockerSpec  `yaml:"docker,omitempty"    json:"docker,omitempty"`
	Process   *DriverProcessSpec `yaml:"process,omitempty"  json:"process,omitempty"`
}

// NotebookDriverSpec is DriverSpec for a Notebook. It differs only in its
// docker block, which carries the container options only the notebook
// docker driver applies (NotebookDockerSpec).
type NotebookDriverSpec struct {
	Placement PlacementSpec       `yaml:"placement,omitempty" json:"placement,omitempty"`
	K8s       *DriverK8sSpec      `yaml:"k8s,omitempty"       json:"k8s,omitempty"`
	Docker    *NotebookDockerSpec `yaml:"docker,omitempty"    json:"docker,omitempty"`
	Process   *DriverProcessSpec  `yaml:"process,omitempty"  json:"process,omitempty"`
}

// PlacementSpec selects the execution runtime. Each Piper installation owns
// exactly one runtime; a non-empty value must match that configured runtime.
type PlacementSpec struct {
	// Runtime selects the execution environment: baremetal | docker | k8s.
	Runtime string `yaml:"runtime,omitempty" json:"runtime,omitempty"`
}

// ResourceSpec is a Kubernetes resource hint.
// Translated to container resource requests and limits by K8s drivers.
type ResourceSpec struct {
	CPU    string `yaml:"cpu,omitempty"    json:"cpu,omitempty"`
	Memory string `yaml:"memory,omitempty" json:"memory,omitempty"`
	GPU    string `yaml:"gpu,omitempty"    json:"gpu,omitempty"`
}

// DriverK8sSpec holds Kubernetes-specific driver settings.
// The templates use a custom UnmarshalYAML because yaml.v3 is incompatible with
// corev1 json tags and resource.Quantity — we round-trip through sigs.k8s.io/yaml.
type DriverK8sSpec struct {
	Image           string                 `yaml:"image,omitempty"             json:"image,omitempty"`
	Namespace       string                 `yaml:"namespace,omitempty"         json:"namespace,omitempty"`
	Replicas        int                    `yaml:"replicas,omitempty"          json:"replicas,omitempty"`
	ImagePullPolicy string                 `yaml:"image_pull_policy,omitempty" json:"image_pull_policy,omitempty"`
	Resources       ResourceSpec           `yaml:"resources,omitempty"         json:"resources,omitempty"`
	PodTemplate     corev1.PodTemplateSpec `yaml:"-"                           json:"pod_template,omitempty"`
	// ServiceTemplate and IngressTemplate say how a ModelService is exposed.
	// Nil means not written: a plain ClusterIP Service, and no Ingress.
	ServiceTemplate *ServiceTemplate `yaml:"-" json:"service_template,omitempty"`
	IngressTemplate *IngressTemplate `yaml:"-" json:"ingress_template,omitempty"`
}

// ServiceTemplate is the user's start for a service's Kubernetes Service.
type ServiceTemplate struct {
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              corev1.ServiceSpec `json:"spec,omitempty"`
}

// IngressTemplate is the user's start for a service's Ingress.
type IngressTemplate struct {
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              networkingv1.IngressSpec `json:"spec,omitempty"`
}

// reservedSecretPrefix starts the name of every Secret Piper creates (task
// Secrets, serving access Secrets). A pod_template must not reference one:
// in a shared namespace it could read another task's store access.
const reservedSecretPrefix = "piper-"

func reservedSecret(name string) bool { return strings.HasPrefix(name, reservedSecretPrefix) }

// Validate rejects a pod_template that references a Secret Piper owns
// (volumes[].secret, volumes[].projected.sources[].secret,
// env[].valueFrom.secretKeyRef, envFrom[].secretRef, in every container and
// init container) or mounts a hostPath volume, which reaches node files
// outside the project (docs/design/project-isolation.md §6). It also rejects
// what a service_template or ingress_template may not say.
func (s *DriverK8sSpec) Validate() error {
	if s == nil {
		return nil
	}
	spec := s.PodTemplate.Spec
	for _, v := range spec.Volumes {
		if v.HostPath != nil {
			return fmt.Errorf("driver.k8s.pod_template: volume %q: hostPath volumes are not allowed", v.Name)
		}
		if v.Secret != nil && reservedSecret(v.Secret.SecretName) {
			return fmt.Errorf("driver.k8s.pod_template: volume %q: Secret %q is reserved for Piper", v.Name, v.Secret.SecretName)
		}
		if v.Projected != nil {
			for _, src := range v.Projected.Sources {
				if src.Secret != nil && reservedSecret(src.Secret.Name) {
					return fmt.Errorf("driver.k8s.pod_template: volume %q: Secret %q is reserved for Piper", v.Name, src.Secret.Name)
				}
			}
		}
	}
	containers := append(append([]corev1.Container{}, spec.InitContainers...), spec.Containers...)
	for _, c := range containers {
		for _, e := range c.Env {
			if e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil && reservedSecret(e.ValueFrom.SecretKeyRef.Name) {
				return fmt.Errorf("driver.k8s.pod_template: container %q env %q: Secret %q is reserved for Piper", c.Name, e.Name, e.ValueFrom.SecretKeyRef.Name)
			}
		}
		for _, from := range c.EnvFrom {
			if from.SecretRef != nil && reservedSecret(from.SecretRef.Name) {
				return fmt.Errorf("driver.k8s.pod_template: container %q envFrom: Secret %q is reserved for Piper", c.Name, from.SecretRef.Name)
			}
		}
	}
	if err := s.ServiceTemplate.validate(); err != nil {
		return fmt.Errorf("driver.k8s.service_template: %w", err)
	}
	if err := s.IngressTemplate.validate(); err != nil {
		return fmt.Errorf("driver.k8s.ingress_template: %w", err)
	}
	return nil
}

// RejectExposure refuses the two templates for a kind that has no Service or
// Ingress of its own to apply them to: a pipeline step, a notebook.
func (s *DriverK8sSpec) RejectExposure() error {
	if s == nil {
		return nil
	}
	if s.ServiceTemplate != nil {
		return fmt.Errorf("driver.k8s.service_template is only for a ModelService")
	}
	if s.IngressTemplate != nil {
		return fmt.Errorf("driver.k8s.ingress_template is only for a ModelService")
	}
	return nil
}

func (t *ServiceTemplate) validate() error {
	if t == nil {
		return nil
	}
	if err := validateTemplateMeta(t.ObjectMeta); err != nil {
		return err
	}
	if t.Spec.Selector != nil {
		return fmt.Errorf("spec.selector is set by Piper")
	}
	for i, p := range t.Spec.Ports {
		if p.TargetPort != (intstr.IntOrString{}) {
			return fmt.Errorf("spec.ports[%d].targetPort is set by Piper: every port leads to run.port", i)
		}
	}
	// Piper's own proxy calls the Service, so an ExternalName would send it to
	// an address of the user's choice.
	if t.Spec.Type == corev1.ServiceTypeExternalName {
		return fmt.Errorf("spec.type ExternalName is not allowed")
	}
	// An external IP takes over traffic to any address (CVE-2020-8554).
	if len(t.Spec.ExternalIPs) > 0 {
		return fmt.Errorf("spec.externalIPs is not allowed")
	}
	return nil
}

func (t *IngressTemplate) validate() error {
	if t == nil {
		return nil
	}
	if err := validateTemplateMeta(t.ObjectMeta); err != nil {
		return err
	}
	if t.Spec.DefaultBackend != nil {
		return fmt.Errorf("spec.defaultBackend is set by Piper")
	}
	for i, r := range t.Spec.Rules {
		if r.HTTP == nil {
			continue
		}
		for j, p := range r.HTTP.Paths {
			if p.Backend != (networkingv1.IngressBackend{}) {
				return fmt.Errorf("spec.rules[%d].http.paths[%d].backend is set by Piper", i, j)
			}
		}
	}
	for i, tls := range t.Spec.TLS {
		if reservedSecret(tls.SecretName) {
			return fmt.Errorf("spec.tls[%d]: Secret %q is reserved for Piper", i, tls.SecretName)
		}
	}
	return nil
}

// validateTemplateMeta allows labels and annotations. The keys Piper sets
// among those are the k8s driver's to refuse; it is what knows them.
func validateTemplateMeta(meta metav1.ObjectMeta) error {
	meta.Labels, meta.Annotations = nil, nil
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if len(fields) > 0 {
		field := slices.Sorted(maps.Keys(fields))[0]
		return fmt.Errorf("metadata.%s is set by Piper; only labels and annotations can be written", field)
	}
	return nil
}

type driverK8sAlias struct {
	Image           string       `yaml:"image,omitempty"`
	Namespace       string       `yaml:"namespace,omitempty"`
	Replicas        int          `yaml:"replicas,omitempty"`
	ImagePullPolicy string       `yaml:"image_pull_policy,omitempty"`
	Resources       ResourceSpec `yaml:"resources,omitempty"`
	PodTemplate     yaml.Node    `yaml:"pod_template,omitempty"`
	ServiceTemplate yaml.Node    `yaml:"service_template,omitempty"`
	IngressTemplate yaml.Node    `yaml:"ingress_template,omitempty"`
}

func (s *DriverK8sSpec) UnmarshalYAML(value *yaml.Node) error {
	allowed := map[string]struct{}{
		"image": {}, "namespace": {}, "replicas": {}, "image_pull_policy": {},
		"resources": {}, "pod_template": {}, "service_template": {}, "ingress_template": {},
	}
	if value.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(value.Content); i += 2 {
			key := value.Content[i].Value
			if _, ok := allowed[key]; !ok {
				return fmt.Errorf("field %s not found in type manifest.DriverK8sSpec", key)
			}
		}
	}
	var a driverK8sAlias
	if err := value.Decode(&a); err != nil {
		return err
	}
	s.Image = a.Image
	s.Namespace = a.Namespace
	s.Replicas = a.Replicas
	s.ImagePullPolicy = a.ImagePullPolicy
	s.Resources = a.Resources
	if a.PodTemplate.Kind != 0 {
		if err := decodePodTemplate(&a.PodTemplate, &s.PodTemplate); err != nil {
			return err
		}
	}
	if err := decodeTemplate("service_template", &a.ServiceTemplate, &s.ServiceTemplate); err != nil {
		return err
	}
	return decodeTemplate("ingress_template", &a.IngressTemplate, &s.IngressTemplate)
}

func decodeTemplate[T any](field string, node *yaml.Node, dst **T) error {
	*dst = nil
	if node.Kind == 0 {
		return nil
	}
	raw, err := yaml.Marshal(node)
	if err != nil {
		return err
	}
	if err := sigsyaml.UnmarshalStrict(raw, dst); err != nil {
		return fmt.Errorf("driver.k8s.%s: %w", field, err)
	}
	return nil
}

// MarshalJSON keeps the pod_template's written empty values, which say to drop
// a default. A step reaches its launcher as JSON.
func (s DriverK8sSpec) MarshalJSON() ([]byte, error) {
	type plain DriverK8sSpec
	podTemplate, err := podTemplateFields(s.PodTemplate)
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		plain
		PodTemplate any `json:"pod_template,omitempty"`
	}{plain(s), podTemplate})
}

func (s DriverK8sSpec) MarshalYAML() (interface{}, error) {
	type alias struct {
		Image           string       `yaml:"image,omitempty"`
		Namespace       string       `yaml:"namespace,omitempty"`
		Replicas        int          `yaml:"replicas,omitempty"`
		ImagePullPolicy string       `yaml:"image_pull_policy,omitempty"`
		Resources       ResourceSpec `yaml:"resources,omitempty"`
		PodTemplate     interface{}  `yaml:"pod_template,omitempty"`
		ServiceTemplate interface{}  `yaml:"service_template,omitempty"`
		IngressTemplate interface{}  `yaml:"ingress_template,omitempty"`
	}
	a := alias{
		Image:           s.Image,
		Namespace:       s.Namespace,
		Replicas:        s.Replicas,
		ImagePullPolicy: s.ImagePullPolicy,
		Resources:       s.Resources,
	}
	var err error
	if a.PodTemplate, err = podTemplateFields(s.PodTemplate); err != nil {
		return nil, err
	}
	// These two are written whenever they are set: an empty ingress_template
	// asks for an Ingress.
	if a.ServiceTemplate, err = plainYAML(s.ServiceTemplate); err != nil {
		return nil, err
	}
	if a.IngressTemplate, err = plainYAML(s.IngressTemplate); err != nil {
		return nil, err
	}
	return a, nil
}

// plainYAML turns a Kubernetes type into generic values that yaml.v3 can
// encode without its json tags. sigs.k8s.io/yaml handles resource.Quantity etc.
func plainYAML[T any](v *T) (any, error) {
	if v == nil {
		return nil, nil
	}
	raw, err := sigsyaml.Marshal(v)
	if err != nil {
		return nil, err
	}
	var plain any
	err = sigsyaml.Unmarshal(raw, &plain)
	return plain, err
}

// DriverDockerSpec holds the Docker settings every docker driver applies:
// image, resource limits and GPU reservations.
type DriverDockerSpec struct {
	Image    string            `yaml:"image,omitempty"     json:"image,omitempty"`
	CPUs     string            `yaml:"cpus,omitempty"      json:"cpus,omitempty"`
	MemLimit string            `yaml:"mem_limit,omitempty" json:"mem_limit,omitempty"`
	ShmSize  string            `yaml:"shm_size,omitempty"  json:"shm_size,omitempty"`
	Deploy   *DockerDeploySpec `yaml:"deploy,omitempty"    json:"deploy,omitempty"`
}

// NotebookDockerSpec is the docker block of a Notebook: the common settings
// plus the container options the notebook docker driver applies. Pipeline
// steps and model services use DriverDockerSpec, so strict decoding rejects
// these fields there.
type NotebookDockerSpec struct {
	DriverDockerSpec `yaml:",inline"`
	ReadOnly         bool     `yaml:"read_only,omitempty"    json:"read_only,omitempty"`
	User             string   `yaml:"user,omitempty"         json:"user,omitempty"`
	NetworkMode      string   `yaml:"network_mode,omitempty" json:"network_mode,omitempty"`
	Tmpfs            []string `yaml:"tmpfs,omitempty"        json:"tmpfs,omitempty"`
	// Volumes names entries of the server's notebook docker volume
	// allowlist to mount.
	Volumes []string `yaml:"volumes,omitempty" json:"volumes,omitempty"`
}

// DockerDeploySpec mirrors Docker Compose deploy.resources for GPU reservations.
type DockerDeploySpec struct {
	Resources DockerDeployResources `yaml:"resources,omitempty" json:"resources,omitempty"`
}

type DockerDeployResources struct {
	Reservations *DockerReservations `yaml:"reservations,omitempty" json:"reservations,omitempty"`
}

type DockerReservations struct {
	Devices []DockerDevice `yaml:"devices,omitempty" json:"devices,omitempty"`
}

type DockerDevice struct {
	Driver       string   `yaml:"driver,omitempty"       json:"driver,omitempty"`
	Count        string   `yaml:"count,omitempty"        json:"count,omitempty"`
	DeviceIDs    []string `yaml:"device_ids,omitempty"   json:"device_ids,omitempty"`
	Capabilities []string `yaml:"capabilities,omitempty" json:"capabilities,omitempty"`
}

// DriverProcessSpec holds baremetal process-specific driver settings.
type DriverProcessSpec struct {
	// Env selects the Python environment: venv path, "conda:<name>", or empty for auto-detect.
	Env string `yaml:"env,omitempty"  json:"env,omitempty"`
	// GPUs sets CUDA_VISIBLE_DEVICES: "0", "0,1", "all".
	GPUs string `yaml:"gpus,omitempty" json:"gpus,omitempty"`
}
