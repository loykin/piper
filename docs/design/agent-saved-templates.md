# Pipelines that an AI agent writes

> Status: Implemented

## Problem

Over MCP an agent could start runs of a saved template, but only change their
parameters. To change a command, an image or a metric it had to ask a person to
paste its YAML into the editor, which the person then ran without a look at what had
changed. An agent that knew nothing of Piper also had to guess the order of the tools,
and stopped at a notebook server that was not running.

## Non-goals

- Running YAML that is not a saved version.
- Changing or deleting a version, deploying, schedules, credentials, or creating a
  notebook server over MCP.
- Approving over MCP, whoever holds the token.
- A second policy for templates that agents wrote.

## Design

**`piper_save_pipeline_template`** saves a new template, or the next version of the one
with the same `metadata.name`, through `template.Service.Submit`, which REST uses too:
one check, one order of writes. What is wrong with the YAML is the answer. It takes the member role and
runs nothing, so the execution policy does not stop it.

A version keeps who saved it (`created_by`) and the MCP client's name (`client_id`),
which is empty when a person did. The list marks it, the details name both.

**A run of it follows the project's policy, like any other.** Under `approval_required`
the admin has to see what is new, so the request shows:

- that an agent saved the version, above the decision;
- what it runs differently: every changed command, source, image, driver setting
  and what the end of a run starts, by step;
- the whole YAML, with the added and removed lines.

It is compared with the last version **a person** saved. Compared with the version
before, an agent could save a harmful one and then a harmless change to it, and the
admin would see only the second.

Under `allowed` nobody looks. The policy's choices say that this includes pipelines
the agent wrote.

**`piper_start_notebook_server`** starts a stopped server. It runs none of the agent's
code, so it needs no approval, but it is refused under `disabled`. The refusal of a
stopped server names it.

**`initialize` answers instructions**: the order of the tools, that an admin
approves, how often to read again, and what is not possible. The save tool's description says
how a step gets parameters, keeps files and records metrics, which no YAML shows. They are fixed text.
What people or agents wrote, such as a template's description, stays out of them,
because a client follows instructions and only reads the answers of tools.

**`piper_start_runs` names the parameters nothing checked** (`unchecked_params`) when
the template declares none: a misspelled name otherwise runs with the default.

## Tree nodes changed

- [pipelines-templates](../architecture/components.md#pipelines-templates): the service
  and the author.
- [notebooks](../architecture/components.md#notebooks): the start tool, the instructions.
- [ui](../architecture/components.md#ui): the request's comparison, the policy's text.

## State: new or changed owners

`pipeline_templates.created_by` and `client_id`, written once by `template.Service`.

## Interfaces changed

- contract-mcp: two tools, `unchecked_params`, the instructions.
- contract-rest: `PipelineTemplate.created_by` and `client_id`; a missing workspace file
  at submit answers 400 instead of 500.
- contract-db: migration 00008.

## Interactions with existing features

- Schedules name a version by id, so a version an agent saves changes none.
- `client_id` is what the client calls itself, no proof. That an agent saved the version
  is certain: only MCP sets it.
- Remote Member: served by the owner, over the relay.

## Conflicts with principles and ADRs

It lifts the non-goal of [agent-run-requests](agent-run-requests.md) that an agent
gives no YAML. A run still starts from a saved version only.

## Alternatives

- YAML in `piper_start_runs`: the run would name no version to repeat or compare.
- Holding the save for approval: two approvals for one run, and nothing runs yet.
- A stricter policy for templates of agents: one that may run any notebook code gains
  nothing by it.

## Test plan

Refusals and authorship in Go; an agent's version, its comparison and its approval in
a browser over the real MCP endpoint; the way from the instructions to compared runs
over MCP alone.

## Rollout notes

A project whose policy is `allowed` lets agents run pipelines they wrote from this
version on. Set it to `approval_required` to look first.
