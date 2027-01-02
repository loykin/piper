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
  | `PIPER_INPUT_DIR` | always; root of materialized inputs | `ExecConfig.Env` (`internal/pipeline/executor/executor.go`) |
  | `PIPER_OUTPUT_DIR` | always; this step's output directory | same |
  | `PIPER_RUN_ID` | always | same |
  | `PIPER_STEP_NAME` | always | same |
  | `PIPER_SCHEDULED_AT`, `PIPER_RUN_STARTED_AT`, `PIPER_DATA_INTERVAL_END` | when the run carries that value (RFC 3339, UTC) | same |
  | `CUDA_VISIBLE_DEVICES`, `ROCR_VISIBLE_DEVICES` | on baremetal with `driver.process.gpus` | `baremetaldriver.Driver.Start`, in the agent's environment (`process.GPUEnv`, as for every process) |
  | `PIPER_PARAMS_FILE` | always; YAML file of the run's params, types preserved | `CommandExecutor` (`internal/pipeline/executor/command.go`) |
  | `PIPER_PARAM_<name>` | one per param, name as given; a string as is, anything else as JSON (`proto.ParamText`, which the MLflow export uses too) | same |
  | `PIPER_SCRIPT_PATH` | only when the step has `run.path` or a fetched source | same |
  | `PIPER_PREPARED_DIR` | only with `run.reuse_prepare`; the directory that `prepare` makes | `prepareReused` (`internal/pipeline/executor/reuse.go`) |

  A struct that reads parameters from JSON has them as `proto.Params`, never as
  `map[string]any`: that makes every number a float64 and changes an integer over
  2^53. One of more than 64 bits is refused.

  Adding a variable means adding it in the code above and to this table in
  the same change.
- **Reusing what `prepare` made** (`run.reuse_prepare`,
  [why](../../design/reuse-prepare.md)). The agent takes the directory from
  `internal/prepared`, which locks it: shared while a step uses it, exclusive while one
  makes or deletes it. Its name is `prepareKey`: the commands and what their text names.
  Do not add a tool's own files or commands there; the text must name them. The path must
  stay the same for one key, because what is in it (a venv's scripts) holds it. The agent
  has the directory only with `--prepared-root`, so a container makes it every time.
- **Step metrics.** What a step writes to report metrics (`.metrics.json`,
  `PIPER_METRIC` lines) is documented for users in the README's
  [Step metrics](../../../README.md#step-metrics); change it there with the
  code. The file is read by `readFinalMetrics`
  (`internal/pipeline/worker/agent/runner.go`) and stored by
  `persistTaskMetrics`; the lines are read from the attempt's stored log by
  `persistLogMetrics` (`internal/execplane/steplog.go`). Both run once, when the
  attempt's result was applied; nothing reads metrics while a step runs.
- **Task file and argv.** The step's `proto.Task` travels only as a file
  (0600 under `OutputDir/work/.results` on baremetal, copied into a docker
  container, the per-task Secret volume on k8s). Besides `project_id`, the
  step and pipeline JSON, `env` and `source_snapshot`, it carries
  `access`: `{storage_url, token}`, planned by the composed step planner (`access.DirectSteps`/`StoreSteps`) in the
  dispatch backend right before `Driver.Start`
  ([storage](storage.md#configuration-and-reachability)). The agent opens
  the store only from `task.Access` and refuses to start without it.
  `piper agent exec` argv is only `--task-file`, `--result-file`,
  `--input-dir`, `--output-dir` and, on baremetal, `--prepared-root`
  (`agent.BuildAgentExec`); no store URL
  or token is ever on argv or in the container's env.
- A step using `$PIPER_SCRIPT_PATH` needs `run.path` or a git source
  (`validateScriptPathUse`); the executor exports it only then. The agent
  fetches a git source, or the template snapshot named by the task's
  `source_snapshot` for a `local` step with `run.path`
  (`internal/srcfetch`).

## `run.command` Execution — No Shell

`internal/pipeline/executor/command.go`'s `CommandExecutor` runs `step.run.command`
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
hint text `internal/pipeline/worker/agent/runner.go`'s `uploadOutputs` adds to
that error. `outputs[].path` itself is always relative to the step's own
output directory (`stepOutputDir`, `objectkey.StepWorkspace(--output-dir,
p, run, step)`: `OutputDir/work/projects/<p>/runs/<pipeline>/<run>/<step>` on
baremetal, `/piper-outputs/projects/<p>/runs/<pipeline>/<run>/<step>` in a container;
distinct per step), not the pipeline's `OutputDir` root or the previous
step's directory. Outputs are uploaded to
`objectkey.Artifact(p, run, step, name)` and inputs downloaded from it; the
task's `project_id` names the project, and the agent needs the task's
`access`.

## Stored pipelines and templates

- A stored pipeline is the text the user submitted, byte for byte
  (`TestSubmittedTemplateReadsBackByteForByte`, `internal/execplane`). The
  server never writes into it: what it assigns goes in a column. A
  template's version number is `pipeline_templates.version`; a run copies
  it to `runs.pipeline_version` when it starts (`runSource`,
  `internal/runlifecycle`). A `metadata.version` the author wrote is that
  number: a template takes it (409 when it exists), a raw-YAML run shows it.
- Step sources are `git` or `local` (`run.source`; empty means `local`). A
  `local` step with `run.path` reads a template snapshot
  (`pipeline.UsesSnapshot`), so it runs only from a template version: a raw
  run or schedule with such a step answers 400
  (`pipeline.ErrLocalSourceNeedsTemplate`).
- A run started from a version records `runs.template_version_id`; its task
  carries `source_snapshot`, the snapshot key derived from the version
  (`objectkey.Snapshot(p, id)`) at start,
  rerun, retry and recovery. The YAML on the run is the version's text
  verbatim. If the version was deleted, rerun answers 400
  `template version <id> no longer exists`; recovery and retry end the run
  failed with that cause on its steps.
- For an experiment, `run.NewRunResponse` derives
  [`Run.step_inputs`](../../reference/openapi.yaml) by step name from the run's
  own `pipeline_yaml` and `params_json`. Keep both original fields. Each step
  has `defaults` from its params and `effective` from `proto.MergeParams`,
  the same operation the agent uses. All run overrides reach every step,
  including keys without a default. These are configured inputs even for a
  skipped step. Omit `step_inputs` for other runs or unreadable snapshots.
  Never consult a live template to reconstruct historical inputs.
  `Run.metric_definitions` is `spec.metrics` of the same YAML, for every run.
- Template-based execution — Run, Deploy and Sweep — goes through
  `internal/template`'s endpoints, which pass the version id to the run
  lifecycle (`runlifecycle.RunRequest` / `SweepRequest`
  `TemplateVersionID`). The generic run API (`POST /runs`,
  `internal/pipeline/run`) takes raw `yaml`, which it requires. A sweep
  starts only from a template version (`POST /pipeline-templates/{id}/sweep`;
  the sweep types live in `internal/template`); there is no raw-YAML sweep.
  `pipeline.ParamProblems` is the one check of a run's values against
  `spec.parameters`: `StartRun`, `StartSweep` (all trials before the first run)
  and both schedule creations call it. The UI shows declarations and the
  server's message and checks nothing itself. A pipeline without declarations
  takes any key, because a command may read one no step lists; one with them
  refuses unknown keys. A rule between parameters stays in the command.
  One sweep starts at most `template.MaxSweepRuns` (100) runs, else 400; the
  UI's limit and the spec's `maxItems` are tested against it.
- Every operation that starts one run — `POST /runs`, `/runs/{id}/rerun`,
  `/pipeline-templates/{id}/run` — answers `201` with `RunCreated {run_id}`
  (`run.RunCreatedResponse`). A new start path answers the same;
  `TestRunStartOperationsAnswerRunCreated` (`internal/execplane`) checks the
  spec.

## Runs over MCP

- `internal/pipeline/run/mcptools` gives the project's MCP server its read
  tools: template versions, experiments, and runs with their parameters and
  latest metrics. They use the REST response types and the same `RunHooks`, so
  an MCP client reads no more than `GET /runs` answers.
- A server fault is logged and named without its cause; metrics that could not
  be read are an error, never a run without metrics.
- Logs and artifacts are read in parts, because an agent takes an answer in whole:
  at most 64 KiB of text (`maxAnswerBytes`) with where to go on. A step's log comes
  through `run.AttemptLog`, as over REST, and `BeforeGetLogs` guards it. An artifact
  file comes through `run.ArtifactProvider.Open`; a notebook is written out as its
  cells, without images, and what is not UTF-8 text gives only its size.
- `artifact_contents` in the project's `notebook_execution_policy` (default true, set by
  a project admin) is checked for contents only, not for names and sizes. Logs do not
  follow it.
- An agent starts runs only through `runrequest.Service.Create`: a saved version,
  never YAML in the call, checked with `CheckSweep` before it is stored, then started or held
  as the project's execution policy says. A new tool that starts runs goes
  through it too, and checks the member role itself (`write` in `tools.go`),
  because the endpoint admits viewers.
- An agent saves a version through `template.Service.Submit`, like the REST route, with
  its `client_id`. Nothing over MCP approves, or changes or deletes a version. The
  approval compares an agent's version with the last one a **person** saved
  (`lastByPerson` in `versions.ts`), never with another of an agent.
- A start that did not finish stays `starting` and `Recover` runs it again under
  the same operation id (`TestAnInterruptedStartIsContinued`).

## Retry and Rerun

- **Retry** (`POST /runs/{id}/retry`) continues a failed run from where it
  failed; **Rerun** starts the same thing again from the beginning, as a new
  run. Neither takes a subset of the steps.
- Retry creates no run and copies nothing. `run.Repository.ReopenFailed` puts
  the run back to `running` and every step that is not `done` back to
  `pending` with its `attempts`, only when the run is `failed` (else 409 with
  its status). `continueRun` (`internal/runlifecycle/recovery.go`) then hands
  it to the queue: the same function that continues a run after a restart.
  Change that function, never add a second path.
- A step's attempt number never starts again: the runtime key contains it,
  and a reused key returns the earlier attempt's stored result. The automatic
  retries (`maxAttempts`) are counted from the retry.
- What a run hands its steps is on its record. `runInputs` turns the record
  into parameters and `proto.BuiltinVars` for retry, recovery and rerun; a
  new input needs a column on `runs` and a line there, or it is lost on all
  three (`TestRunInputsSurvive`). A rerun has its own `RunStartedAt`, keeps
  the experiment and the name as it is now, and has no `schedule_id`: it would use up the schedule's
  `max_runs`.

## Schedules

- A schedule holds exactly one of `pipeline_yaml` (created on the Schedules
  page) or `template_version_id` (deployed from a version); the database
  enforces it with a CHECK. The version reference is a foreign key, so
  deleting a version a schedule uses answers 409 naming the schedule
  (`template.ErrVersionInUse`).
- `ClaimOneShotRun` disables a once/immediate schedule and stamps
  `last_run_at`; `next_run_at` keeps the requested time ("Scheduled At").
