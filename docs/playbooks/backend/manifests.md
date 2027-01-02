# Manifests

> Read this when: changing the Pipeline/Notebook/ModelService/TensorBoard YAML kinds, their validation, or workload names.
> Parent: [components.md#contract-manifest](../../architecture/components.md#contract-manifest)

"Manifest" refers to the shared YAML kind envelope that `Pipeline`,
`Notebook`, `ModelService` and `TensorBoard` all embed — not a single unrelated concept:

- `internal/manifest.TypeMeta` (`apiVersion`, `kind`) and `ObjectMeta` (`name`,
  `version`, `project_id`, `labels`, `description`, `tags`) are embedded by
  `internal/pipeline.Pipeline`, `internal/notebook.Notebook`,
  `internal/serving.ModelService` and `internal/tensorboard.Manifest`. Every accepted manifest uses `apiVersion: piper/v1` and
  exactly one of `kind: Pipeline`, `kind: Notebook`,
  `kind: ModelService` or `kind: TensorBoard`. The parsers (`manifest.RequireTypeMeta`) reject a
  missing, partial, or mismatched envelope. `Validate()` alone accepts an
  empty envelope (`ValidateTypeMeta`) so in-process domain objects can omit
  it; user input must go through a parser. There is no migration for
  envelope-less records.
- `internal/manifest.DriverSpec` (placement + per-runtime `k8s`/`docker`/
  `process` sub-specs) and `ResourceSpec` (cpu/memory/gpu) back
  `spec.driver` on Pipeline steps, Pipeline `spec.defaults` and TensorBoard.
  ModelService uses `manifest.ServiceDriverSpec` and Notebook
  `manifest.NotebookDriverSpec`: the same, with what only that kind has.
  `PlacementSpec` contains only `runtime`.
- **A setting acts where it is written.** A runtime's block is read by that
  runtime's driver alone. A definition may hold the block of another runtime, and
  nothing there reads it.
- A field exists in a kind's schema only if that kind's drivers apply it
  (`TestEachKindHasItsOwnFields`). `ServiceK8sSpec` adds `replicas`,
  `service_template` and `ingress_template`, `NotebookProcessSpec` adds `env` (the
  Python environment), and a step's `StepOptions` adds `timeout`.
  `DriverDockerSpec` (`image`, `cpus`, `mem_limit`, `shm_size`, `deploy`)
  is what every docker driver applies. `NotebookDockerSpec` adds the
  container options only the notebook docker driver applies: `volumes`
  (names from the server's notebook docker volume allowlist), `read_only`,
  `user`, `tmpfs`, `network_mode`. On any other kind
  these are unknown fields, rejected by strict decoding. To make a driver
  honor a new option, add it to the type that kind decodes into, not to a
  shared type that other kinds would then accept and ignore.
- Each kind's `Validate()` is the authority for what is enforced
  (`internal/pipeline/spec.go`, `internal/notebook/spec.go`, `internal/serving/types.go`,
  `internal/tensorboard/manifest.go`).
  The main checks, as a guide rather than a complete list:
  - Pipeline: `metadata.name` required; ≥1 step; unique step names that are
    valid path components; `depends_on` and `inputs[].from`
    (`step/artifact`) must reference known steps, and the step an input comes
    from must run before it by `depends_on`, direct or through other steps
    (an input alone sets no order); non-empty `run.command`
    and `prepare` entries; `run.source` is `git` or `local` (there is no
    `run.url` or `run.snapshot_prefix`; the snapshot of a `local` step is
    found through the run's template version, see
    [pipelines](pipelines.md#stored-pipelines-and-templates));
    `$PIPER_SCRIPT_PATH` use needs a script (`validateScriptPathUse`); `run.path`, `run.dir`, `run.deps` and
    `outputs[].path` must be relative paths inside the step; each
    `driver.placement.runtime` must be `""`/`baremetal`/`docker`/`k8s`;
    `docker` requires `driver.docker.image`; `k8s` requires
    `driver.k8s.image` and `driver.k8s.namespace`; `on_failure.deploy` is
    rejected; `notify` actions need a `credential_ref` and a valid message
    template; `spec.parameters` declarations are consistent and hold for every
    step's own `params` (`parameters.go`); `spec.metrics` has a unique `name` each
    and a `goal` of `lowest` or `highest` (`metrics.go`). A unit is any text, and
    no run is refused for a metric it did or did not declare.
  - Notebook: `metadata.name` is a valid workload name and not reserved
    (`history`), plus the same runtime/image/namespace rules, with `k8s`
    additionally requiring `spec.volume.size` (except when binding an
    existing volume). An empty `driver.placement.runtime` is allowed — it
    means "use the runtime this installation is configured with", resolved
    at dispatch time; there is only ever one candidate.
  - ModelService: `metadata.name` is a valid workload name and not reserved
    (`history`, `predict`), exactly one model source (`from_artifact` or
    `from_upload`, an upload name of the same project; `from_uri` is an
    unknown field), a non-empty run command and `run.prepare` entries
    (`manifest.ValidatePrepare`), a valid TCP port, and the same
    runtime/image/namespace rules as Pipeline.
  - TensorBoard: a valid workload name, `spec.logs.from_artifact`, a run command and
    `run.prepare` entries as a ModelService has them, and
    the same runtime rules. It has no `port` (the driver chooses) and no `health_path`.
- All user-submitted kinds use `manifest.DecodeStrict`: unknown fields and
  multiple YAML documents are rejected. One
  exception: `driver.k8s.pod_template` is re-decoded with the non-strict
  `sigs.k8s.io/yaml` (`internal/manifest/podtemplate.go`), so unknown keys inside a
  pod template are not rejected by Piper.
- `manifest.DriverK8sSpec.Validate` (called by `Pipeline.Validate` for each
  resolved step, by `Notebook.Validate`, `ModelService.Validate` and `tensorboard.Parse`) rejects a `pod_template` that
  references a Secret named `piper-*` (`volumes[].secret`,
  `projected.sources[].secret`, `env[].valueFrom.secretKeyRef`,
  `envFrom[].secretRef`, in containers and init containers) or mounts a
  `hostPath` volume: Piper's own Secrets carry store access, and node files
  are outside the project ([storage](storage.md#configuration-and-reachability)).
- A pod starts from three templates, each on top of the one before
  (`manifest.MergePodTemplate`, the only merge rule): the server's
  `runtime.pod_template`, `spec.defaults` of a pipeline, and the workload's own.
  The server's is merged by the driver when it makes the pod, never into a stored
  definition, so changing it reaches the next pod and nothing else. A written
  empty value drops a default; `manifest.PodTemplate` keeps it in YAML and JSON, because a step reaches its launcher as JSON. The server's
  has no containers (`ValidateDefaultPodTemplate`), and the pod that reads a
  notebook volume does not use it: it must run where the volume is.
- In the merged template, the container of the
  workload's name (`step`, `notebook`, `serving`, `tensorboard`; `k8smanifest.NamedContainer`) is
  the workload's, others are sidecars, and `image_pull_policy` of `driver.k8s`
  replaces that container's only when given. Each of `driver.k8s.resources` that is
  given becomes that container's request and limit (`k8smanifest.SetResources`, the
  only place for it; `gpu` is `nvidia.com/gpu`), and what the template says of other
  resources stays. So another vendor's GPU needs the template alone.
- `driver.k8s.service_template` and `driver.k8s.ingress_template` are the user's
  start for a ModelService's Service and Ingress: `metadata` and `spec` of the
  Kubernetes types, decoded strictly. A field Piper sets is an error, never
  replaced in silence. `ServiceK8sSpec.Validate` refuses any `metadata` but
  labels and annotations, a Service's `selector` and `targetPort`, and an
  Ingress's backends. It also refuses a Service of type `ExternalName` or with
  `externalIPs`, and a `tls.secretName` that starts with `piper-`. The labels
  and annotations Piper sets are the k8s serving driver's to refuse
  (`ValidateSpec`). What else a template says is for the cluster to judge.
- `internal/manifest/k8s` is a **separate, unrelated** helper package for the
  real Kubernetes objects Piper creates: label/annotation constants
  (`LabelManagedBy`, `LabelWorkloadID`, `AnnotationRunID`, etc.), selector
  and label builders (`ManagedSelector`, `WorkloadLabels`,
  `WorkloadAnnotations`, `LabelValue`), object-name
  helpers (`SafeName`, `SafeNameMax`). It
  is not a schema and has no `Validate()` — do not confuse it with the YAML
  manifest kinds above.

## Workload names

- Notebook, ModelService and TensorBoard names are validated, never sanitized, with
  `manifest.ValidateWorkloadName` (an RFC 1123 DNS label): they appear in
  the proxy base URL as given and in the runtime object names. Runtime
  object names are derived from the project and the name; a derivation must
  map distinct (project, name) pairs to distinct objects.
- Every K8s object name goes through `k8smanifest.SafeName` (63 chars) or
  `SafeNameMax` (`internal/manifest/k8s/metadata.go`): names that fit are only
  sanitized; over-long names are cut and suffixed with a hash of the full
  input, so long names sharing a prefix stay distinct. The notebook and
  serving drivers and the pipeline K8s launcher (Job and task-Secret names)
  all use it — don't add another sanitizer.
