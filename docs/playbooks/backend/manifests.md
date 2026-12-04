# Manifests

> Read this when: changing the Pipeline/Notebook/ModelService YAML kinds, their validation, or workload names.

"Manifest" refers to the shared YAML kind envelope that `Pipeline`,
`Notebook`, and `ModelService` all embed — not a single unrelated concept:

- `pkg/manifest.TypeMeta` (`apiVersion`, `kind`) and `ObjectMeta` (`name`,
  `version`, `project_id`, `labels`, `description`, `tags`) are embedded by
  `pkg/pipeline.Pipeline`, `pkg/notebook.Notebook`, and
  `pkg/serving.ModelService`. Every accepted manifest uses `apiVersion: piper/v1` and
  exactly one of `kind: Pipeline`, `kind: Notebook`, or
  `kind: ModelService`. Missing, partial, or mismatched envelopes are rejected;
  legacy envelope-less records must be migrated instead of silently accepted.
- Shared `pkg/manifest.DriverSpec` (placement + per-runtime `k8s`/`docker`/
  `process` sub-specs) and `ResourceSpec` (cpu/memory/gpu) back
  `spec.driver` on all three kinds. Canonical `PlacementSpec` contains only
  `runtime`; strict API parsing rejects the removed `worker` and `label`
  fields. Stored manifests from before this change can still carry those
  fields in their saved YAML text (Pipeline templates, Notebook records,
  ModelService records) —
  `internal/manifestmigrate` (`piper manifest migrate [--apply]`) scans and cleans those up. Notebook/ModelService are rewritten in
  place; Pipeline templates get a new version with the field removed rather
  than a mutated old version, since template versions are otherwise
  immutable everywhere else in the codebase.
- Fields actually enforced by each kind's `Validate()`:
  - Pipeline: `metadata.name` required; ≥1 step; unique step names;
    `depends_on` must reference known steps; each `driver.placement.runtime`
    must be `""`/`baremetal`/`docker`/`k8s`; `docker` requires
    `driver.docker.image`; `k8s` requires `driver.k8s.image` and
    `driver.k8s.namespace`.
  - Notebook: `metadata.name` plus the same runtime/image/namespace rules,
    with `k8s` additionally
    requires `spec.volume.size`. An empty `driver.placement.runtime` is
    allowed — it means "use whatever runtime this Piper installation is
    configured with," resolved at dispatch time, not "pick among candidates"
    (there is only ever one candidate: this installation).
  - ModelService: `metadata.name`, exactly one model source, a non-empty run
    command, a valid TCP port, and the same runtime/image/namespace rules as
    Pipeline.
- All user-submitted kinds use `manifest.DecodeStrict`: unknown fields,
  multiple YAML documents, and removed placement fields are rejected.
- `pkg/manifest/k8s` is a **separate, unrelated** helper package — just
  label/annotation constants (`LabelManagedBy`, `LabelWorkloadID`,
  `AnnotationRunID`, etc.) used to stamp and later select the real
  Kubernetes objects Piper creates. It is not a schema and has no
  `Validate()` — do not confuse it with the YAML manifest kinds above.

## Workload names

- Notebook and ModelService names are validated, never sanitized, with
  `manifest.ValidateWorkloadName` (an RFC 1123 DNS label): they become
  container, StatefulSet and Deployment names and the proxy base URL, and
  sanitizing mapped distinct names onto one runtime object.
