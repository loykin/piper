# Pipelines, Steps and Templates

> Read this when: changing the step agent/executor, pipeline storage, schedules, or template Run/Deploy/Sweep.

## Step contract

- The three runtimes differ only in **providing the environment** (a container
  from the step image, or the baremetal host). Step execution is the same
  agent code everywhere: fetch source → `run.prepare` → `run.command` →
  collect outputs, with the `PIPER_SCRIPT_PATH` / `PIPER_INPUT_DIR` /
  `PIPER_OUTPUT_DIR` / `PIPER_PARAMS_FILE` / `PIPER_PARAM_<name>` contract.
  The executor knows nothing about Python, venvs, papermill, pip, or uv —
  notebook and script steps are editor templates that expand into visible
  `prepare`/`command` text (`docs/design/pipeline-execution-templates.md`). Don't add
  tool-specific branches or auto-install steps to the agent; add or change a
  template instead.
- A step using `$PIPER_SCRIPT_PATH` needs `run.path` or a fetched source
  (`validateScriptPathUse`); the executor exports it only then.

## `run.command` Execution — No Shell

`pkg/pipeline/executor/command.go`'s `CommandExecutor` runs `step.run.command`
via `exec.Command(step.Run.Command[0], step.Run.Command[1:]...)` directly —
there is no shell in between. Redirection (`>`, `>>`), pipes (`|`), and
control operators (`&&`, `;`) are only interpreted if the step's own command
list *is* a shell invocation: `command: ["sh", "-c", "echo hi > out.txt"]`,
not `command: ["echo", "hi", ">", "out.txt"]` (the latter passes `>` and
`out.txt` to `echo` as literal arguments — every `outputs:`-writing example
under `examples/` wraps its command in `sh -c` for exactly this reason).
This silently "succeeds" (exit 0, nothing written) rather than erroring, so
it only surfaces later as a missing-file `uploadOutputs` failure — see the
hint text `pkg/pipeline/worker/agent/runner.go`'s `uploadOutputs` adds to
that error. `outputs[].path` itself is always relative to the step's own
output directory (`stepOutputDir`, distinct per step), not the pipeline's
`OutputDir` root or the previous step's directory.

## Stored pipelines and templates

- A stored pipeline is the text the user submitted. When the server must add
  a field (template `metadata.version`, run-time `snapshot_prefix`), edit the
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
