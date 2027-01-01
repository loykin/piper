package pipeline

import (
	"errors"
	"fmt"
	"github.com/loykin/piper/internal/proto"
	"path"
	"slices"
	"strings"
	"text/template"

	"github.com/loykin/piper/internal/manifest"
)

// Pipeline is the top-level structure of a piper Pipeline YAML definition.
type Pipeline struct {
	manifest.TypeMeta `yaml:",inline"`
	Metadata          manifest.ObjectMeta `yaml:"metadata"`
	Spec              PipelineSpec        `yaml:"spec"`
}

// Validate checks that the pipeline definition is structurally correct.
func (p *Pipeline) Validate() error {
	if err := manifest.ValidateTypeMeta(p.TypeMeta, "Pipeline"); err != nil {
		return err
	}
	if p.Metadata.Name == "" {
		return fmt.Errorf("pipeline name is required")
	}
	if len(p.Spec.Steps) == 0 {
		return fmt.Errorf("pipeline must have at least one step")
	}
	names := make(map[string]bool)
	for _, s := range p.Spec.Steps {
		if s.Name == "" {
			return fmt.Errorf("step name is required")
		}
		if err := validatePathComponent("step name", s.Name); err != nil {
			return err
		}
		if names[s.Name] {
			return fmt.Errorf("duplicate step name: %s", s.Name)
		}
		names[s.Name] = true
	}
	for _, s := range p.Spec.Steps {
		for _, dep := range s.DependsOn {
			if !names[dep] {
				return fmt.Errorf("step %q depends on unknown step %q", s.Name, dep)
			}
		}
		if len(s.Run.Command) == 0 {
			return fmt.Errorf("step %q: run.command is required", s.Name)
		}
		switch s.Run.Source {
		case "", "local", "git":
		default:
			return fmt.Errorf("step %q: run.source must be git or local, got %q", s.Name, s.Run.Source)
		}
		for i, command := range s.Run.Prepare {
			if len(command) == 0 {
				return fmt.Errorf("step %q prepare[%d] command is empty", s.Name, i)
			}
		}
		if err := validateScriptPathUse(s); err != nil {
			return err
		}
		if err := validateReusePrepare(s); err != nil {
			return err
		}
		for field, value := range map[string]string{
			"run.path": s.Run.Path, "run.dir": s.Run.Dir,
		} {
			if err := validateRelativePath(fmt.Sprintf("step %q %s", s.Name, field), value, true); err != nil {
				return err
			}
		}
		for i, dep := range s.Run.Deps {
			if err := validateRelativePath(fmt.Sprintf("step %q run.deps[%d]", s.Name, i), dep, false); err != nil {
				return err
			}
		}
		for i, input := range s.Inputs {
			if err := validatePathComponent(fmt.Sprintf("step %q inputs[%d].name", s.Name, i), input.Name); err != nil {
				return err
			}
			parts := strings.Split(input.From, "/")
			if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
				return fmt.Errorf("step %q inputs[%d].from must be stepName/artifactName", s.Name, i)
			}
			if !names[parts[0]] {
				return fmt.Errorf("step %q inputs[%d] references unknown step %q", s.Name, i, parts[0])
			}
			if !runsBefore(p.Spec.Steps, parts[0], s.Name) {
				return fmt.Errorf("step %q takes an input from step %q but may start before it ends: connect them (depends_on: [%s])", s.Name, parts[0], parts[0])
			}
			if err := validatePathComponent(fmt.Sprintf("step %q inputs[%d] artifact", s.Name, i), parts[1]); err != nil {
				return err
			}
		}
		for i, output := range s.Outputs {
			if err := validatePathComponent(fmt.Sprintf("step %q outputs[%d].name", s.Name, i), output.Name); err != nil {
				return err
			}
			if err := validateRelativePath(fmt.Sprintf("step %q outputs[%d].path", s.Name, i), output.Path, false); err != nil {
				return err
			}
		}
	}
	if err := p.validateParameters(); err != nil {
		return err
	}
	if err := p.validateMetrics(); err != nil {
		return err
	}
	if p.Spec.Defaults != nil {
		if err := p.Spec.Defaults.Driver.K8s.RejectExposure(); err != nil {
			return fmt.Errorf("defaults: %w", err)
		}
	}
	resolved := p.ApplyDefaults()
	for _, s := range resolved.Spec.Steps {
		if err := s.Driver.K8s.RejectExposure(); err != nil {
			return fmt.Errorf("step %q: %w", s.Name, err)
		}
		if err := s.Driver.K8s.Validate(); err != nil {
			return fmt.Errorf("step %q: %w", s.Name, err)
		}
	}
	if p.Spec.OnFailure != nil && p.Spec.OnFailure.Deploy != nil {
		return fmt.Errorf("on_failure.deploy is not supported")
	}
	for outcome, actions := range map[string]*OnOutcome{"on_success": p.Spec.OnSuccess, "on_failure": p.Spec.OnFailure} {
		if actions == nil {
			continue
		}
		for i, action := range actions.Notify {
			if strings.TrimSpace(action.CredentialRef) == "" {
				return fmt.Errorf("%s.notify[%d].credential_ref is required", outcome, i)
			}
			if len(action.Message) > 4096 {
				return fmt.Errorf("%s.notify[%d].message must not exceed 4096 bytes", outcome, i)
			}
			if action.Message != "" {
				if _, err := template.New("notification").Option("missingkey=error").Parse(action.Message); err != nil {
					return fmt.Errorf("%s.notify[%d].message: %w", outcome, i, err)
				}
			}
		}
	}
	return nil
}

func validatePathComponent(label, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is required", label)
	}
	if value == "." || value == ".." || strings.ContainsAny(value, `/\`) {
		return fmt.Errorf("%s must be a single path-safe name", label)
	}
	return nil
}

func validateRelativePath(label, value string, allowEmpty bool) error {
	if value == "" {
		if allowEmpty {
			return nil
		}
		return fmt.Errorf("%s is required", label)
	}
	normalized := strings.ReplaceAll(value, `\`, "/")
	if strings.HasPrefix(normalized, "/") {
		return fmt.Errorf("%s must be relative", label)
	}
	for _, part := range strings.Split(normalized, "/") {
		if part == ".." {
			return fmt.Errorf("%s must not escape its workspace", label)
		}
	}
	if path.Clean(normalized) == ".." || strings.HasPrefix(path.Clean(normalized), "../") {
		return fmt.Errorf("%s must not escape its workspace", label)
	}
	return nil
}

type PipelineSpec struct {
	Defaults *PipelineDefaults `yaml:"defaults,omitempty"`
	// Parameters declares, by name, what a run may give in place of the steps' params.
	Parameters map[string]Parameter `yaml:"parameters,omitempty"`
	// Metrics says what the steps' metrics mean, in the order to show them.
	Metrics   []Metric   `yaml:"metrics,omitempty"`
	Steps     []Step     `yaml:"steps"`
	OnSuccess *OnOutcome `yaml:"on_success,omitempty"`
	OnFailure *OnOutcome `yaml:"on_failure,omitempty"`
}

// PipelineDefaults provides step-level defaults applied when a step omits driver fields.
// Routing (placement) and image defaults are expressed here so individual steps can override.
type PipelineDefaults struct {
	Driver manifest.DriverSpec `yaml:"driver,omitempty"`
}

// OnOutcome defines best-effort actions to run after a terminal outcome.
type OnOutcome struct {
	Deploy *DeployTrigger `yaml:"deploy,omitempty"`
	Notify []NotifyAction `yaml:"notify,omitempty"`
}

type NotifyAction struct {
	CredentialRef string `yaml:"credential_ref" json:"credential_ref"`
	Message       string `yaml:"message,omitempty" json:"message,omitempty"`
}

// DeployTrigger automatically redeploys a ModelService after a successful run.
type DeployTrigger struct {
	Service  string `yaml:"service"`  // ModelService name
	Artifact string `yaml:"artifact"` // "step/artifact" from this run
}

type Step struct {
	Name      string               `yaml:"name"`
	Options   manifest.SpecOptions `yaml:"options,omitempty"`
	Run       Run                  `yaml:"run"`
	Driver    manifest.DriverSpec  `yaml:"driver,omitempty"`
	Params    proto.Params         `yaml:"params,omitempty"`
	Inputs    []Artifact           `yaml:"inputs,omitempty"`
	Outputs   []Artifact           `yaml:"outputs,omitempty"`
	DependsOn []string             `yaml:"depends_on,omitempty"`
}

type Run struct {
	// Source is "git" or "local" (empty means local). A local step with a
	// path runs from its run's template snapshot (see UsesSnapshot).
	Source string `yaml:"source,omitempty" json:"source,omitempty"`
	Repo   string `yaml:"repo,omitempty" json:"repo,omitempty"`
	Branch string `yaml:"branch,omitempty" json:"branch,omitempty"`
	Path   string `yaml:"path,omitempty" json:"path,omitempty"`
	// CredentialRef names a git credential to use for git auth.
	CredentialRef string     `yaml:"credentialRef,omitempty" json:"credentialRef,omitempty"`
	Deps          []string   `yaml:"deps,omitempty" json:"deps,omitempty"`       // extra files/dirs to snapshot alongside the entry point
	Prepare       [][]string `yaml:"prepare,omitempty" json:"prepare,omitempty"` // commands run before the entry point
	// ReusePrepare runs Prepare only when the directory it makes,
	// $PIPER_PREPARED_DIR, was not made before from the same inputs.
	ReusePrepare bool     `yaml:"reuse_prepare,omitempty" json:"reuse_prepare,omitempty"`
	Dir          string   `yaml:"dir,omitempty" json:"dir,omitempty"` // sub-directory name for the source checkout
	Command      []string `yaml:"command,omitempty" json:"command,omitempty"`
}

// ErrLocalSourceNeedsTemplate rejects a raw-YAML run or schedule whose steps
// read source: local. Only a template version has a snapshot to read it from.
var ErrLocalSourceNeedsTemplate = errors.New("run uses source: local; run it from a pipeline template version")

// UsesSnapshot reports whether this step reads its run's template snapshot:
// a local (or empty) source with a path.
func (r Run) UsesSnapshot() bool {
	return (r.Source == "" || r.Source == "local") && r.Path != ""
}

// UsesSnapshot reports whether any step of pl reads its run's template
// snapshot. It is the one rule for "this pipeline needs a template version":
// template submit, run start and schedule create all use it.
func UsesSnapshot(pl *Pipeline) bool {
	for _, s := range pl.Spec.Steps {
		if s.Run.UsesSnapshot() {
			return true
		}
	}
	return false
}

type Artifact struct {
	Name string `yaml:"name"`
	Path string `yaml:"path"`
	From string `yaml:"from,omitempty"` // "stepName/outputName"
}

// ApplyDefaults returns a copy of the pipeline with defaults.driver merged into
// every step that has not set its own value for each field. The original is not modified.
func (p *Pipeline) ApplyDefaults() *Pipeline {
	if p.Spec.Defaults == nil {
		return p
	}
	d := p.Spec.Defaults.Driver
	out := *p
	steps := make([]Step, len(p.Spec.Steps))
	for i, s := range p.Spec.Steps {
		s.Driver = mergeDriverSpec(d, s.Driver)
		steps[i] = s
	}
	spec := out.Spec
	spec.Steps = steps
	out.Spec = spec
	return &out
}

// mergeDriverSpec returns a DriverSpec where base fields fill in zero values of override.
func mergeDriverSpec(base, override manifest.DriverSpec) manifest.DriverSpec {
	if override.Placement.Runtime == "" {
		override.Placement.Runtime = base.Placement.Runtime
	}
	override.K8s = mergeK8sDriverSpec(base.K8s, override.K8s)
	override.Docker = mergeDockerDriverSpec(base.Docker, override.Docker)
	if override.Process == nil && base.Process != nil {
		override.Process = base.Process
	}
	return override
}

func mergeK8sDriverSpec(base, override *manifest.DriverK8sSpec) *manifest.DriverK8sSpec {
	if base == nil {
		return override
	}
	if override == nil {
		out := *base
		return &out
	}
	out := *override
	if out.Image == "" {
		out.Image = base.Image
	}
	if out.Namespace == "" {
		out.Namespace = base.Namespace
	}
	if out.Replicas == 0 {
		out.Replicas = base.Replicas
	}
	if out.ImagePullPolicy == "" {
		out.ImagePullPolicy = base.ImagePullPolicy
	}
	if out.Resources.CPU == "" {
		out.Resources.CPU = base.Resources.CPU
	}
	if out.Resources.Memory == "" {
		out.Resources.Memory = base.Resources.Memory
	}
	if out.Resources.GPU == "" {
		out.Resources.GPU = base.Resources.GPU
	}
	out.PodTemplate = manifest.MergePodTemplate(base.PodTemplate, out.PodTemplate)
	return &out
}

func mergeDockerDriverSpec(base, override *manifest.DriverDockerSpec) *manifest.DriverDockerSpec {
	if base == nil {
		return override
	}
	if override == nil {
		out := *base
		return &out
	}
	out := *override
	if out.Image == "" {
		out.Image = base.Image
	}
	return &out
}

// validateScriptPathUse rejects a step whose command or prepare uses
// $PIPER_SCRIPT_PATH while nothing sets it: the executor exports it only for
// a step with run.path or a git source. Without this check
// the step ran with the variable empty and failed at runtime — a Python task
// added from the editor palette without a script did exactly that.
func validateScriptPathUse(s Step) error {
	if s.Run.Path != "" || s.Run.Source == "git" {
		return nil
	}
	if argvNames(s.Run.Command, "PIPER_SCRIPT_PATH") || prepareNames(s, "PIPER_SCRIPT_PATH") {
		return fmt.Errorf("step %q uses $PIPER_SCRIPT_PATH but has no run.path (or git source) to set it", s.Name)
	}
	return nil
}

// PreparedDirVar names the directory a step's prepare makes and its command
// uses when run.reuse_prepare is on.
const PreparedDirVar = "PIPER_PREPARED_DIR"

// validateReusePrepare rejects a step that would skip a prepare which makes
// something elsewhere, and one that names the directory without having it.
func validateReusePrepare(s Step) error {
	named := prepareNames(s, PreparedDirVar)
	if s.Run.ReusePrepare && !named {
		return fmt.Errorf("step %q: run.reuse_prepare needs run.prepare commands that write to $%s", s.Name, PreparedDirVar)
	}
	if !s.Run.ReusePrepare && (named || argvNames(s.Run.Command, PreparedDirVar)) {
		return fmt.Errorf("step %q uses $%s but does not set run.reuse_prepare", s.Name, PreparedDirVar)
	}
	return nil
}

func argvNames(argv []string, variable string) bool {
	return slices.ContainsFunc(argv, func(arg string) bool { return strings.Contains(arg, variable) })
}

func prepareNames(s Step, variable string) bool {
	return slices.ContainsFunc(s.Run.Prepare, func(argv []string) bool { return argvNames(argv, variable) })
}

// RuntimeValidator checks a pipeline against the one runtime this
// installation runs (placement.runtime and the runtime's own driver block).
// Each runtime backend implements it; the composition root picks one, and
// the run lifecycle and template submit call it before accepting a pipeline.
type RuntimeValidator interface {
	ValidatePipeline(*Pipeline) error
}
