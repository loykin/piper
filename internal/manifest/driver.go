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

// A driver block holds what only one runtime has, and that runtime's driver
// alone reads it. A kind's own type has the fields that the kind has, so that
// strict decoding refuses a setting that nothing would apply.

// DriverSpec describes where and how to run a pipeline step or a TensorBoard.
// "What to run" (command, port, etc.) belongs in each domain's Run block.
type DriverSpec struct {
	Placement PlacementSpec      `yaml:"placement,omitempty" json:"placement,omitempty"`
	K8s       *DriverK8sSpec     `yaml:"k8s,omitempty"       json:"k8s,omitempty"`
	Docker    *DriverDockerSpec  `yaml:"docker,omitempty"    json:"docker,omitempty"`
	Process   *DriverProcessSpec `yaml:"process,omitempty"   json:"process,omitempty"`
}

// ServiceDriverSpec is DriverSpec for a ModelService, which has replicas and
// an address on K8s.
type ServiceDriverSpec struct {
	Placement PlacementSpec      `yaml:"placement,omitempty" json:"placement,omitempty"`
	K8s       *ServiceK8sSpec    `yaml:"k8s,omitempty"       json:"k8s,omitempty"`
	Docker    *DriverDockerSpec  `yaml:"docker,omitempty"    json:"docker,omitempty"`
	Process   *DriverProcessSpec `yaml:"process,omitempty"   json:"process,omitempty"`
}

// NotebookDriverSpec is DriverSpec for a Notebook, which chooses container
// options on docker and a Python environment on baremetal.
type NotebookDriverSpec struct {
	Placement PlacementSpec        `yaml:"placement,omitempty" json:"placement,omitempty"`
	K8s       *DriverK8sSpec       `yaml:"k8s,omitempty"       json:"k8s,omitempty"`
	Docker    *NotebookDockerSpec  `yaml:"docker,omitempty"    json:"docker,omitempty"`
	Process   *NotebookProcessSpec `yaml:"process,omitempty"   json:"process,omitempty"`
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

// DriverK8sSpec holds the Kubernetes settings of every kind.
type DriverK8sSpec struct {
	Image           string       `yaml:"image,omitempty"             json:"image,omitempty"`
	Namespace       string       `yaml:"namespace,omitempty"         json:"namespace,omitempty"`
	ImagePullPolicy string       `yaml:"image_pull_policy,omitempty" json:"image_pull_policy,omitempty"`
	Resources       ResourceSpec `yaml:"resources,omitempty"         json:"resources,omitempty"`
	PodTemplate     PodTemplate  `yaml:"pod_template,omitempty"      json:"pod_template,omitzero"`
}

// ServiceK8sSpec is the k8s block of a ModelService.
type ServiceK8sSpec struct {
	DriverK8sSpec `yaml:",inline"`
	Replicas      int `yaml:"replicas,omitempty" json:"replicas,omitempty"`
	// ServiceTemplate and IngressTemplate say how the service is exposed. Nil
	// means not written: a plain ClusterIP Service, and no Ingress.
	ServiceTemplate *ServiceTemplate `yaml:"service_template,omitempty" json:"service_template,omitempty"`
	IngressTemplate *IngressTemplate `yaml:"ingress_template,omitempty" json:"ingress_template,omitempty"`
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
// outside the project (docs/design/project-isolation.md §6).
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
	return nil
}

// Validate also rejects what a service_template or ingress_template may not say.
func (s *ServiceK8sSpec) Validate() error {
	if s == nil {
		return nil
	}
	if err := s.DriverK8sSpec.Validate(); err != nil {
		return err
	}
	if err := s.ServiceTemplate.validate(); err != nil {
		return fmt.Errorf("driver.k8s.service_template: %w", err)
	}
	if err := s.IngressTemplate.validate(); err != nil {
		return fmt.Errorf("driver.k8s.ingress_template: %w", err)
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

// The Kubernetes types have json tags only, which yaml.v3 does not read. So a
// template goes through sigs.k8s.io/yaml, strictly.

func (t *ServiceTemplate) UnmarshalYAML(node *yaml.Node) error {
	type plain ServiceTemplate
	return decodeTemplate("service_template", node, (*plain)(t))
}

func (t *IngressTemplate) UnmarshalYAML(node *yaml.Node) error {
	type plain IngressTemplate
	return decodeTemplate("ingress_template", node, (*plain)(t))
}

func (t ServiceTemplate) MarshalYAML() (any, error) { return plainYAML(&t) }
func (t IngressTemplate) MarshalYAML() (any, error) { return plainYAML(&t) }

func decodeTemplate(field string, node *yaml.Node, dst any) error {
	raw, err := yaml.Marshal(node)
	if err != nil {
		return err
	}
	if err := sigsyaml.UnmarshalStrict(raw, dst); err != nil {
		return fmt.Errorf("driver.k8s.%s: %w", field, err)
	}
	return nil
}

// plainYAML turns a Kubernetes type into generic values that yaml.v3 can
// encode without its json tags. sigs.k8s.io/yaml handles resource.Quantity etc.
func plainYAML[T any](v *T) (any, error) {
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
	// GPUs names the devices that the process sees: "0", "0,1", "all".
	GPUs string `yaml:"gpus,omitempty" json:"gpus,omitempty"`
}

// NotebookProcessSpec is the process block of a Notebook.
type NotebookProcessSpec struct {
	DriverProcessSpec `yaml:",inline"`
	// Env selects the Python environment: venv path, "conda:<name>", or empty for auto-detect.
	Env string `yaml:"env,omitempty" json:"env,omitempty"`
}
