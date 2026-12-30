# Logs and artifacts for an AI agent

> Status: Implemented. The tree holds the lasting rules:
> [contract-mcp](../architecture/components.md#contract-mcp),
> [pipelines playbook](../playbooks/backend/pipelines.md#runs-over-mcp) and the README
> section "Connect an AI agent (MCP)". This doc keeps only why.

## Problem

An agent could start runs over MCP and compare their metrics, but not find out why one
failed: it saw the step's error, not its log, and no file the run had written.

## Non-goals

- No upload, change or delete of files, and no download of binary files.
- No other files of the project (uploads, models): only what a run kept.

## Key choices and why

- **The whole log, not only its end.** The error is at the end, its cause often is not: a
  warning during the installation, the size of the data, the epoch where a loss jumped.
  An answer is short all the same, because an agent takes it in whole: the end by
  default, any part by line number, or the lines that match a search.
- **Contents of text files, and notebooks as cells.** An executed notebook as JSON is
  mostly base64 images. Its source, printed output and errors are what is read.
- **One switch per project for contents, on by default.** An agent reads with the role of
  its token's holder, who can open the same files. Handing them to an AI provider is a
  decision of its own when they hold personal data. It is a column beside the execution
  policy, since the same admins set both on the same page. Logs do not follow it: without
  them an agent cannot find a fault, and stored secrets are already masked in them.

## Interactions with existing features

- Scoping: the run is looked up in the project first, and the project is in every key.
- Runtimes: the log is the stored file, or the runtime's own while the step runs.
- Storage backend: a store has no ranged read, so a late part of a long file is read from
  its start and thrown away up to there.
- Remote Member: served by the owner, over the relay. The switch is the owner's row and
  goes with the project.
- `PUT /notebook-execution-policy` changes only the fields it names, so a client that
  sends only `mcp_policy` works as before.

## Alternatives

- Only the last lines and the list of files: not enough to debug.
- MCP resources instead of tools: clients differ in whether a model can open them itself.
