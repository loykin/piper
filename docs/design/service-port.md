# The service's port is written once

> Status: Implemented

## Problem

A service's port has two holders: `spec.run.port`, which Piper checks and proxies to, and
the user's program, which opens it. Nothing connects them. In the usability test of
2026-12-27 three of five users failed here: the form's Port was changed and the program
stayed on 8000 (`Address already in use`), or Piper asked a port nobody listened on for
10 minutes. The README states the rule ("Piper does not pass the port"); no user saw it.

Cloud Run and Knative pass the chosen port to the program as `PORT`, and a program that
reads it cannot disagree with the platform.

## Non-goals

- Choosing a free port. `run.port` stays the user's; two services on one baremetal host
  still need two ports, and the second fails at once with the program's own message.
- A shorter wait than 10 minutes. Loading a large model takes minutes.
- Checking that the program reads the variable.

## Design

Every runtime gives the service `PIPER_SERVICE_PORT`, the value of `run.port`, beside
`PIPER_SERVICE_NAME`. It expands in `run.command` like the other two. `run.port` is the one
place the port is written:

- the example's `serve.py` reads it;
- the form's Triton, MLflow and vLLM commands use `$PIPER_SERVICE_PORT` instead of a
  number. TorchServe takes its port from a config file only, so it keeps its 8080;
- the Port field says "Your program must listen on it: it is in `$PIPER_SERVICE_PORT`."

`PIPER_SERVICE_PORT` and not `PORT`: every variable Piper sets starts with `PIPER_`, and
`PORT` would change programs that already read it for something else. Kubernetes itself
sets `<SERVICE>_SERVICE_PORT` for a Service named `piper`; a variable written on the
container wins over it.

## Tree nodes changed

- L1: [serving](../architecture/components.md#serving), what a service is given.
- L2: [serving](../playbooks/backend/serving.md); README "Model serving", where the
  sentence "Piper does not pass the port" is replaced.

## State: new or changed owners

None. `services.yaml` already holds the port.

## Interfaces changed

The environment of a service workload (README "Model serving"): one variable more.
A program that ignores it works as before.

## Interactions with existing features

- Runtimes: the variable is set where `PIPER_SERVICE_NAME` is: `serving.WorkloadEnv`,
  which both drivers use.
- Restart and `on_success.deploy` go through the same place. A service adopted after a
  server restart keeps the environment it was started with.
- `options.env` naming the same variable: as for `PIPER_SERVICE_NAME` today.
- Scoping, deletion, status, retention, roles, storage, remote Member: not touched.

## Conflicts with principles and ADRs

None. It removes the second holder of one value (P5: replace, no compatibility path).

## Alternatives

- Only a help text on the Port field: the value is still written twice.
- Failing early when another port is open: guesses at the program and adds a check per
  runtime.

## Test plan

One case per driver that hands it on; the example deployed on a port other than
8000 on baremetal, docker and k8s.

## Rollout notes

An example template added earlier keeps its hard-coded 8000 and works on 8000.
