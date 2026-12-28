# Hand a secret to a workload

> File: [`secrets.yaml`](../../examples/guide/secrets.yaml)

Do not write a secret into a manifest: every member of the project can read a
manifest, exactly as it was submitted
([ADR 0012](../decisions/0012-definitions-are-returned-as-stored.md)).

1. On **Credentials**, create a credential of kind `generic` with a name
   (`training-db`) and one or more keys (`password`).
2. Name the credential and the key where the variable is set:

```yaml
      options:
        env:
          - name: LOG_LEVEL
            value: info
          - name: DB_PASSWORD
            valueFrom:
              credentialRef:
                name: training-db   # the credential
                key: password       # a key in its data
```

A notebook and a service take the same list under `spec.options.env`.

- Piper reads the value when the workload starts. After **Rotate**, the next run or the
  next start has the new one. It replaces the whole credential: enter every key again,
  since one left out is removed. Values that change separately belong in separate
  credentials.
- A value is never shown again, not even to who wrote it. In logs and error messages it
  is replaced with `[REDACTED]`. An environment variable written as a plain value is
  no secret, and stays readable there.
- A credential belongs to one project.
- A missing credential or key fails the step or the start, with the reason.

## Other kinds

| Kind | Used by |
|---|---|
| `generic` | `options.env`, as above |
| `git` | `run.credentialRef` of a step that clones a repository |
| `slack`, `webhook` | [Alerts](alerts.md) |
| `mlflow` | The MLflow integration |
| `s3` | The server's own storage (`storage.credentialRef` of the configuration), not a project's workloads |

On bare metal a workload runs as the same user as Piper and can read what Piper can. For
projects that must not see each other's data use Docker or Kubernetes
([trust boundary](../architecture/overview.md#33-trust-boundary-per-runtime)).
