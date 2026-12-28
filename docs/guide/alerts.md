# Get alerts

> Files: [`alert-rule-event.json`](../../examples/guide/alert-rule-event.json),
> [`alert-rule-metric.json`](../../examples/guide/alert-rule-metric.json),
> [`alerts.yaml`](../../examples/guide/alerts.yaml)

## 1. Where to send

Create a credential on **Credentials**:

- `slack`: `webhook_url` is the address of a Slack incoming webhook.
- `webhook`: `url` is any address that takes a POST with JSON. A key `header_<Name>`
  adds a header, for example `header_Authorization`.

Piper calls public `https` addresses only. For a receiver on your own network, or over
`http`, the server's operator adds it to `outbound` in the
[configuration](../../README.md#outbound-urls). **Test** on the credential sends a message.

## 2. When

There are two ways. A rule is for the whole project, and a pipeline can have its own.

### A rule

On **Alert Rules**, or with `POST /api/projects/{project_id}/alert-rules`:

```json
{
  "name": "failed runs",
  "on": "event",
  "event_type": "run.completed",
  "when": "fields.status == \"failed\"",
  "notify": ["ops-webhook"]
}
```

| `event_type` | When it happens | `fields` |
|---|---|---|
| `run.completed` | A run ended | `status`, `run_id` |
| `service.status` | A service's status changed | `status`, `name` |
| `notebook.running`, `notebook.stopped`, `notebook.failed` | A notebook is so now | `status`, `name` |

`when` is one comparison, `==` or `!=`, with a value in quotes. Without it every such
event matches.

A rule on a metric compares a number that a step
[reported](../../README.md#step-metrics):

```json
{
  "name": "low accuracy",
  "on": "metric",
  "metric_key": "accuracy",
  "condition": "< 0.8",
  "cooldown_seconds": 600,
  "notify": ["ops-webhook"]
}
```

It fires when the step ends, and at most once per `cooldown_seconds` (300 if not given).
An event rule has no cooldown: every matching event is a message.

### In a pipeline

`on_failure.notify` and `on_success.notify` belong to one pipeline and can have a text
of their own:

```yaml
  on_failure:
    notify:
      - credential_ref: team-slack
        message: "{{.PipelineName}} failed: run {{.RunID}} of project {{.ProjectID}}"
```

The text can use `.PipelineName`, `.RunID`, `.ProjectID` and `.Status`.

## What arrives

A webhook gets `title`, `body` and `fields`; Slack gets the title and the body as text.

## When nothing arrives

Open the rule: **Last Matched** says whether it fired, **Last Error** what the receiver
answered. Piper sends a message once and does not try again. For a pipeline's own
`notify` the error is in the server's log.
