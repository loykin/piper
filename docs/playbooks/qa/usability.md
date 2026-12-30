# Usability Evaluation Playbook

> Read this when: a batch of work that changed user-visible flows is
> finished, or preparing a release.
> Parent: [components.md#verification](../../architecture/components.md#verification)

## What this is

A check that someone who does not know Piper can install it and get real
work done with it. The
[page-conventions spec](../../../frontend/e2e/page-conventions.spec.ts) and
the [adversarial QA playbook](adversarial-qa.md) find things that are broken
or inconsistent. Neither measures whether a newcomer succeeds: a flow can be
correct, consistent and still unusable because a term means nothing to the
user, a step is undiscoverable, or an error says what failed but not what to
do.

## When to run it

Run it once, at the **end of a batch** that changed user-visible flows: new
screens, changed navigation, new setup or configuration steps. Typical
points are the end of a refactor series and before a release.

- Not per commit or PR. Per-change work keeps using page-conventions and
  [adversarial QA](adversarial-qa.md#sign-off-criteria).
- Not for backend-only batches with no change to the UI, the CLI, the
  configuration a user writes, or the public docs.
- Agent walkthrough: required at the end of every such batch.
- Human test: required before a release that contains such a batch.

## Task scenarios

These are the maintained list. Each scenario is a goal, not a click path:
give the participant the goal and the starting point, never the steps.
**When a flow changes, update its scenario here in the same change**
([docs/README.md](../../README.md) rule 7); add a scenario for any new
top-level flow.

| ID | Goal given to the participant | Starting point | Success means |
|---|---|---|---|
| T1 | Install Piper and run a first pipeline | A clean checkout and the [README](../../../README.md) | Server running from the quick start, initial admin created on the first visit, a project created, a pipeline submitted from the UI (Templates) and shown `succeeded` in Runs |
| T2 | Serve the model your pipeline produced and call it | T1's run with a model output | A service deployed from Serving ("Deploy Service") using the run's artifact, its endpoint shown in the detail panel, and a request to that endpoint answered |
| T3 | Find out why a run failed | A project with one failed run (seeded with a step that exits non-zero) | The participant names the failing step and the cause from the run detail (status, step logs) without reading server logs |
| T4 | Restart a service and confirm it still serves the same model | T2's service | Service restarted from Serving, back to ready, and the participant can show it serves the same artifact/upload as before (detail panel or Serving's History tab) |
| T5 | Add a remote Member, create a project on it, change that Member's storage settings | A running Home and a second host; README and [`config/piper.yaml`](../../../config/piper.yaml) comments only | Member enrolled with a token from `piper member token` (Home `home.members`, Member `deployment.mode: member`; no certificates), a project created with that Member as Owner Member, and the Member's applied artifact-store settings confirmed on System → Backends with the Member selected (changing them is done in that Member's config file) |
| T6 | First visit with an empty project directory | A fresh Home with no projects (as after T5's Home setup) | The participant understands why there is nothing to see and creates a first project without help |
| T7 | Keep a notebook's files after deleting its server and open them again in a new server | A project with no notebooks | A notebook launched on a volume (Data → Volumes), a file written there, the server deleted, a new server launched on the same volume and the file found |
| T8 | Find out when a notebook server was stopped and what it ran with | A project with one notebook server that was stopped and deleted | The participant names the stop time and the image/settings from the History tab of Notebooks, without reading server logs |
| T9 | Run an existing pipeline every night at 02:00, then also run it for the last three days | A project with one template | A schedule created from the template with the right cron, and a backfill of three days visible as runs linked to the schedule |
| T10 | Try three learning rates for one pipeline and compare the best result with the default | A project with a template whose step reads `lr` and a fixed number of epochs and records accuracy | The participant starts three trials including the default, identifies the best run and its applied learning rate, confirms the epoch count and reports the accuracy difference from the default |
| T11 | Get a notification (webhook) whenever a run of this project fails | A project with a template whose step exits non-zero, and a local HTTP listener to receive the webhook | A credential (or URL) for the webhook, an alert rule for failed runs, two runs failing together, and the listener receiving one notification for each |
| T12 | Send this project's runs to an MLflow Tracking Server | A project with one finished run, and an MLflow Tracking Server URL | An MLflow integration created, its connection test passing, and a run visible in MLflow (or linked from the run detail) |
| T13 | Join a project yourself, then give a teammate read-only access to it and check they cannot change anything | A Home with authentication and a system admin who is not a member of the project | The system admin added as a member, a second user created, added to the project with a read-only role, and, signed in as that user, the participant confirms they can view runs and find no control to create, run or delete |
| T14 | Find out where run metrics are kept and whether that store is healthy | A running installation with one finished run | The participant names the metrics backend and its health from the UI |
| T15 | Let an AI assistant (MCP client) run a notebook cell, then review what it did | A project with a running notebook server; README only | An agent token created in Agent Access → Connect ("New Token", secret shown once with the client setup), an MCP client (e.g. Claude Code) connected with it as the README's "Connect an AI agent (MCP)" describes, a cell requested through it and, under the default `approval_required` policy, approved in Agent Access → Executions after reading the code shown there, and the execution reviewed there (status, client, and the cell with its output) |
| T16 | Serve a model file you already have (not produced by a pipeline) | A project and a local model file | The file uploaded in Service → Models, a service deployed from that upload, and a request to its endpoint answered |
| T17 | Change one value of a commented pipeline and submit it as a new version | A project with a template whose YAML carries comments and one step | "New version" opened from the template, the value changed in the YAML tab, the new version submitted with its comments still in it, and the participant says, from the notice in Design, what an edit there would have done to them |
| T18 | Replace a running service with a new version of the model | A project with a running service and a second upload | The deploy asks for confirmation, and the participant says from it what will stop; the new deployment runs under the same name and the previous one is in Serving's History tab |
| T19 | Build a pipeline of your own in the editor: one task writes data, the next trains on it and keeps a model, then serve that model | A project without templates; the example pipeline may be looked at, not submitted as the result | Two tasks made and connected in Design, the first one's output taken as the second one's input, the run `succeeded`, a service deployed from the second one's output and answering, and the participant says which files are in `$PIPER_MODEL_DIR` and why |
| T20 | Try six combinations of two parameters of one pipeline in one go, see how the loss went in each run, and leave the charts that matter for a colleague | A project with a template that takes a learning rate and a size and records a loss per epoch and an accuracy | One sweep of six runs filled from Value Lists, the participant names the parameter that matters more from the charts, and the experiment has charts of the participant's own choice, one with chosen axes, which a second user sees; the default charts are found again |
| T21 | Let an AI assistant (MCP client) find the best run of an experiment and ask for more runs, and decide on them | T20's experiment and an agent token; README only | The client reads the experiment, its request is found and approved in Agent Access, the runs start under the experiment, and the participant says who asked for them |
| T22 | Get into Piper as somebody without an account, and let that person see one project only | A server with an admin and one project; two browsers | The person asks for an account and understands that they have to wait; the admin finds the request without being told where, and approves it into the project; the person signs in and sees that project. Then the person forgets the password and is back in with their own new one |

Derive each run's concrete expectations (button names, pages, the seeded
data) from the current UI and README before the session, and seed the
starting state (failed run, existing service) so that each task can be run
on its own.

## Layer 1: agent walkthrough

The first filter. Run it at the end of each qualifying batch.

1. Start a fresh agent that has **not** read the source, `docs/` (other
   than this playbook's scenarios) or the batch's diffs. Give it only: the
   running UI's URL, the README, `config/piper.yaml`, and the goals from the
   table above. Do not let the implementer of the batch run it.
2. For each task the agent works only through the browser and the commands
   the README tells a user to run. It does not grep the repo, read the
   OpenAPI spec or call the API by hand unless the README sends it there.
3. It records, per task:
   - success, partial or failure, and the number of steps (page visits,
     clicks, commands) it took;
   - every point where it got stuck or backtracked, and how it recovered;
   - terms it had to guess (e.g. a word that means one thing in ML and
     another in Piper);
   - every error message, and whether the message alone led to a fix;
   - dead ends: pages or buttons that looked like the way forward and
     were not.
4. Rate each finding with the [severity scale](#severity-scale) and tag the
   [heuristic](#heuristic-checklist) it violates.

**Bias.** The agent is more persistent and more technical than a real
newcomer: it reads every word, retries without frustration, and infers
from YAML and error text what a person would give up on. It therefore
under-reports problems. Treat "the agent succeeded" as "no blocker found",
not as "usable". It filters out obvious problems so the human test spends
its time on the rest; it does not replace the human test.

## Layer 2: human test

Run before a release.

### Participants

- 3 to 5 people who have not used Piper, close to the target users: ML
  engineers and data scientists who have run training jobs and used a
  terminal, not Piper's developers.
- One facilitator per session; a second person taking notes if possible.
- Same build, same seeded starting states, same task order for everyone.
- One session does not fit every scenario: give each participant T1 plus
  four or five others, so that each scenario is run by at least three
  participants.

### Facilitator script outline

1. **Intro (2 min).** "We are testing Piper, not you. There are no wrong
   answers. Please think aloud: say what you are looking for, what you
   expect, and what surprises you. I can't help during the tasks; I'll
   answer questions at the end." Get consent to record screen and voice.
2. **Background (2 min).** Role, tools they use for pipelines and serving
   today, terminal and Docker/Kubernetes familiarity.
3. **Tasks (about 45 min per session).** Read each goal from the table aloud and hand
   it over on paper. Start the timer when they start. Do not hint, point or
   explain. If they go silent, prompt only with "What are you thinking?"
   or "What are you looking for?". Stop a task at its time limit (T1, T5,
   T11, T12, T13 and T15: 20 min; others: 10 min) or when they give up, and record it as a
   failure.
4. **SUS (3 min).** Hand out the questionnaire below right after the last
   task, before any discussion.
5. **Debrief (5 min).** "What was hardest?", "Where did you expect
   something different?", "Which words were unclear?" Now answer their
   questions.

### Measures

- **Task success rate**: success / partial / failure per task, as a share
  of participants.
- **Time on task**: from handing over the goal to success or stop.
- **Errors**: wrong clicks, wrong pages, commands that failed, each with
  where it happened.
- **SUS**: the System Usability Scale, after all tasks.

### SUS questionnaire and scoring

Each item is rated 1 (strongly disagree) to 5 (strongly agree):

1. I think that I would like to use this system frequently.
2. I found the system unnecessarily complex.
3. I thought the system was easy to use.
4. I think that I would need the support of a technical person to be able
   to use this system.
5. I found the various functions in this system were well integrated.
6. I thought there was too much inconsistency in this system.
7. I would imagine that most people would learn to use this system very
   quickly.
8. I found the system very cumbersome to use.
9. I felt very confident using the system.
10. I needed to learn a lot of things before I could get going with this
    system.

Score: for odd items take (rating − 1), for even items take (5 − rating),
sum the ten values and multiply by 2.5, giving 0–100 per participant. Report
the mean. 68 is about average; below 68 means the release needs work on the
top findings before it ships.

### Recording template

One row per participant per task:

| Participant | Task | Result (S/P/F) | Time | Errors (count: where) | Stuck points / quotes | Severity of worst issue |
|---|---|---|---|---|---|---|
| P1 | T1 | | | | | |

## Severity scale

Nielsen-style, 0 to 4. Rate by impact on the task, frequency across
participants, and whether the user can recover alone.

| Level | Meaning | For the release |
|---|---|---|
| 4 Catastrophe | User cannot complete the task, or loses data or work | Blocks the release |
| 3 Major | User completes only with great effort, a wrong turn they can't undo easily, or most participants hit it | Fix before release; shipping it needs an explicit decision recorded in the release task |
| 2 Minor | Slows the user down; they recover alone | Becomes a task; may ship |
| 1 Cosmetic | Noticed, no effect on success or time | Backlog task, fix when touching the area |
| 0 Not a problem | Disagreement or preference, not a usability issue | Drop |

## Heuristic checklist

Nielsen's ten heuristics, phrased for Piper. Tag every finding with one.

1. **Visibility of system status.** A run's, service's, notebook's and
   Member's state is visible where the user looks, updates without a
   reload, and "unreachable" or "pending" never looks like "fine".
2. **Match with ML vocabulary.** Words mean what an ML engineer expects
   (run, experiment, artifact, model, service). Where Piper's word collides
   with another meaning (a federation Member vs. a project member), the UI
   makes clear which one it means.
3. **User control and freedom.** Every create page has a way back;
   stop, cancel and delete are reachable and say what they will do.
4. **Consistency.** The same action has the same name everywhere (this is
   what page-conventions checks mechanically); the README's terms match the
   UI's.
5. **Error prevention.** Forms reject invalid input before submit;
   destructive actions confirm; defaults work on the configured runtime.
6. **Recognition over recall.** The user picks a pipeline, artifact,
   Member or credential from a list instead of typing an ID they must
   remember from another page.
7. **Flexibility.** YAML and form paths reach the same result; an expert
   can paste a manifest, a newcomer can fill a form.
8. **Minimal design.** Each page shows what the task needs first;
   advanced fields are not mixed into the first thing a newcomer sees.
9. **Errors say how to fix.** An error names what is wrong and what to do
   (which field, which config key, which page), not just a status code or
   an internal message.
10. **Help and documentation.** The README quick start and the
    `config/piper.yaml` comments are enough to finish T1 and T5; an empty
    page says what to do next.

## Output

- Write the report to `.working/usability/usability-YYYY-MM-DD.md`
  (gitignored; [docs/README.md](../../README.md) rule 5). This playbook
  never stores results.
- A finding becomes a task only after the coordinator's first question in
  [Reviewing a change](../workflow.md#reviewing-a-change): it breaks a normal
  use, and the fix removes a cause. Severity alone does not make a task.
- If a scenario no longer matches the product, fix the table above in the
  same change.

Report template:

```markdown
# Usability evaluation — YYYY-MM-DD

Build: <commit>  Runtime: <runtime.type>  Layer: agent | human (n=<N>)
Batch: <what changed>

## Summary
| Task | Success rate | Median time | Worst severity |
|---|---|---|---|
| T1 | | | |
SUS mean (human only): <score>

## Findings (highest severity first)
| # | Severity | Heuristic | Task | Where (page/command) | What happened | Suggested fix | Task link |
|---|---|---|---|---|---|---|---|

## Per-participant records
<recording template rows>

## Notes on the method
<deviations: seeded state, time limits, agent bias observed>
```
