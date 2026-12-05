# Pipelines, Steps and Templates

> Read this when: changing the step agent/executor, pipeline storage, schedules, or template Run/Deploy/Sweep.
> Parent: [components.md#pipelines](../../architecture/components.md#pipelines)

## Step contract

- The three runtimes differ only in **providing the environment** (a container
  from the step image, or the baremetal host). Step execution is the same
  agent code everywhere: fetch source → `run.prepare` → `run.command` →
  collect outputs. The executor knows nothing about Python, venvs, papermill,
  pip, or uv — notebook and script steps are editor templates that expand
  into visible `prepare`/`command` text
  ([design](../../design/pipeline-execution-templates.md),
  [ADR 0003](../../decisions/0003-executor-knows-no-tools.md)). Don't add
  tool-specific branches or auto-install steps to the agent; add or change a
  template instead.
- **Step environment contract.** This list is the single home for it; other
  documents link here. `prepare` and `command` share one environment, which
  is the server process environment plus `options.env` plus resolved
  credentials, plus:

  | Variable | Set | Code |
  |---|---|---|
  | `PIPER_INPUT_DIR` | always; root of materialized inputs | `ExecConfig.Env` (`pkg/pipeline/executor/executor.go`) |
  | `PIPER_OUTPUT_DIR` | always; this step's output directory | same |
  | `PIPER_RUN_ID` | always | same |
  | `PIPER_STEP_NAME` | always | same |
  | `PIPER_SCHEDULED_AT`, `PIPER_RUN_STARTED_AT`, `PIPER_DATA_INTERVAL_END` | when the run carries that value (RFC 3339, UTC) | same |
  | `CUDA_VISIBLE_DEVICES` | when GPUs are assigned | same |
  | `PIPER_PARAMS_FILE` | always; YAML file of the run's params, types preserved | `CommandExecutor` (`pkg/pipeline/executor/command.go`) |
  | `PIPER_PARAM_<name>` | one per param, name as given | same |
  | `PIPER_SCRIPT_PATH` | only when the step has `run.path` or a fetched source | same |

  Adding a variable means adding it in the code above and to this table in
  the same change.
- A step using `$PIPER_SCRIPT_PATH` needs `run.path` or a fetched source
  (`validateScriptPathUse`); the executor exports it only then.

## `run.command` Execution — No Shell

`pkg/pipeline/executor/command.go`'s `CommandExecutor` runs `step.run.command`
via `exec.Command(step.Run.Command[0], step.Run.Command[1:]...)` directly —
there is no shell in between. Redirection (`>`, `>>`), pipes (`|`), and
control operators (`&&`, `;`) are only interpreted if the step's own command
list *is* a shell invocation: `command: ["sh", "-c", "echo hi > out.txt"]`,
not `command: ["echo", "hi", ">", "out.txt"]` (the latter passes `>` and
`out.txt` to `echo` as literal arguments). A step that writes through a
program, such as `python3 train.py` writing under `$PIPER_OUTPUT_DIR`, needs
no shell.
This silently "succeeds" (exit 0, nothing written) rather than erroring, so
it only surfaces later as a missing-file `uploadOutputs` failure — see the
hint text `pkg/pipeline/worker/agent/runner.go`'s `uploadOutputs` adds to
that error. `outputs[].path` itself is always relative to the step's own
output directory (`stepOutputDir`, distinct per step), not the pipeline's
`OutputDir` root or the previous step's directory.

## Stored pipelines and templates

- A stored pipeline is the text the user submitted. When the server must add
  a field (template `metadata.version`, run-time `snapshot_prefix` — today a
  regular YAML field of `run`, see the
  [overview](../../architecture/overview.md) §3.2 for the target), edit the
  YAML node tree with `pipeline.EditYAML` — never re-marshal the parsed
  struct for storage, which rewrites the whole document.
- Template-based execution — Run, Deploy and Sweep — goes through
  `pkg/template`'s endpoints, which apply `rewriteLocalSources` (snapshot
  sources) and the storage-backend check. Never send a template's stored
  `yaml` to the generic run/sweep APIs; it still names the editor's local
  workspace and every step fails to find its files.

## Schedules

- `ClaimOneShotRun` disables a once/immediate schedule and stamps
  `last_run_at`; `next_run_at` keeps the requested time ("Scheduled At").
