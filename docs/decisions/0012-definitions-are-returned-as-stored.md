# 0012. Return definitions as stored; secrets go in credentialRef

- Status: Accepted
- Date: 2026-12-21

## Context

A definition is what a user submits: a pipeline template version, a run's
pipeline YAML and params, a schedule, a ModelService, a Notebook, and the
history snapshots of those. The UI loads a definition and saves it again:
the pipeline editor opens a template version, the schedule form edits a
schedule.

Commit a778190 passed every response YAML through `redact.String`, a regex
that rewrites `password: x` to `password=[REDACTED]`. That changes the
YAML's structure as well as its values, so an edited copy could no longer be
saved as it came. To keep the placeholder from being stored,
`manifest.DecodeStrict` refused any input carrying `[REDACTED]`. The result:
what a user sees is not what is stored, and a user who opens a definition
and saves it has to retype every secret, every time. The regex also only
caught a few key names (`password`, `token`, `secret`, `api_key`,
`access_key`, AWS key IDs), so a secret under any other name went out
anyway.

Piper already has the reference: an env entry names a project credential and
a key (`valueFrom.credentialRef`, `internal/manifest/options.go`), resolved
when the workload starts (`credential.Store.ResolveEnv`). A git step names
its credential with `run.credentialRef`. A definition that uses them holds
no secret.

## How comparable tools do it

- **Kubernetes** returns manifests as stored (`kubectl get -o yaml`).
  Secrets live in Secret objects and a pod references them with
  `secretKeyRef`. Who may read a manifest is decided by RBAC, not by masking
  the manifest.
- **GitHub Actions** shows workflow YAML as written. Secrets are referenced
  as `${{ secrets.X }}` and masked only in logs.
- **Argo Workflows** and **Kubeflow Pipelines** return workflow specs as
  stored, with secrets in Kubernetes Secrets.
- **Airflow** shows DAG code as written, keeps secrets in Connections and
  Variables, and masks in logs and in some UI fields by key name.

The common pattern: definitions as stored, secrets by reference, masking
only on output. Piper follows it, and `credentialRef` is the reference.

## Decision

- A definition goes out exactly as stored: every YAML in a response and a
  run's or schedule's `params_json`. Response constructors do not call
  `redact`. `TestResponseYAMLIsAsStored`
  (`internal/execplane/openapi_yaml_as_stored_test.go`) fails if a
  constructor changes a planted YAML.
- `manifest.DecodeStrict` accepts a document whatever text it holds; the
  `[REDACTED]` refusal (`manifest.ErrRedactedCopy`) is removed.
- Secrets belong in credentials, referenced from a definition by
  `credentialRef`. The README ("Secrets in manifests") and the API
  conventions say so.
- `redact` stays for runtime output: log lines (including the resolved env
  values a workload prints), error and diagnostic messages, metric keys, and
  values exported to an outside system (MLflow params).

## Alternatives considered

- **Redact definitions and refuse a redacted copy on submit** (a778190).
  Rejected: editing no longer round-trips. Every save of a definition with
  an inline secret fails until the user retypes it, the shown text differs
  from the stored one, and the regex protects only a few key names.
- **Redact and merge the stored values back on save.** Rejected: a hidden
  rule that guesses which placeholder maps to which stored value, breaks as
  soon as the user edits around it, and still differs from what is stored.

## Consequences

- An inline secret in a definition is visible to every project member who
  can read that definition (viewer and up), over the API and the UI. That
  is the user's choice against the documented rule; the old regex hid only
  a few key names anyway.
- Opening and saving a definition round-trips; the UI needs no special
  handling of placeholders.
- Playbook rule: [api-conventions](../playbooks/backend/api-conventions.md)
  (response constructors return definitions as stored; `redact` only on
  runtime output).
