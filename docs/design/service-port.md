# The service's port: written once, or not at all

> Status: Implemented

## Problem

A service's port has two holders: `spec.run.port`, which Piper checks and proxies to, and
the user's program, which opens it. Nothing connected them. In the usability test of
2026-12-27 three of five users failed here: the form's Port was changed and the program
stayed on 8000 (`Address already in use`), or Piper asked a port nobody listened on for
10 minutes. `PIPER_SERVICE_PORT` solved that.

What was left is who chooses the number. It was always the user, and the form offered 8000
to everybody. In the test of 2026-12-28 two of five users met `Address already in use` for a
port they had not chosen. The first version of this document accepted that because "the second
fails at once with the program's own message". It does not when the program loads a model
before it listens: until then the first service answers the second one's health check. The
second is `running`, and a prediction through it comes from the other model (reproduced on
baremetal, 9 seconds with a program that loads for 8).

How others do it depends on whether the servers share the ports of one host:

- They do on Nomad and Heroku, and there the platform chooses and tells the program.
  [Nomad](https://developer.hashicorp.com/nomad/docs/job-specification/network) takes a port
  of 20000-32000 and recommends a fixed one only for jobs like load balancers; it does not
  place a job where its fixed port is taken. [Heroku](https://devcenter.heroku.com/articles/dyno-startup-behavior)
  hands over `$PORT`.
- They do not on [Cloud Run](https://docs.cloud.google.com/run/docs/container-contract) and
  KServe, where each has its own address and the default is a constant, 8080.

Baremetal and docker are the first case, k8s the second. Notebooks on a host always worked
like Nomad.

## Non-goals

- A setting for the range that services get their port from.
- One list of ports for notebooks and services, see "Limits".
- A shorter wait than 10 minutes. Loading a large model takes minutes.
- Checking that the program reads the variable.

## Design

**The program is told.** Every runtime gives the service `PIPER_SERVICE_PORT` beside
`PIPER_SERVICE_NAME`. It expands in `run.command` like the other two. The example's `serve.py`
and the form's Triton, MLflow and vLLM commands read it. `PIPER_SERVICE_PORT` and not `PORT`:
every variable Piper sets starts with `PIPER_`, and `PORT` would change programs that already
read it for something else. Kubernetes itself sets `<SERVICE>_SERVICE_PORT` for a Service named
`piper`; a variable written on the container wins over it.

**`run.port` is optional, and the driver decides.** Which ports are taken is known only where
servers are started, so the manager hands on what the user wrote, or nothing.

| | Without `run.port` | With it |
|---|---|---|
| baremetal, docker | a free port of 20000-29999 | that port; refused when another service has it |
| k8s | 8000: every service has its own address | that port |

On a host this is `hostserver.Runtime`'s, in one step with the name: `Start` takes a server
without a port, chooses one of the range the runtime was made with, and returns the server it
started. It passes over a port of another server that starts or runs, whether it listens yet or
not, and one that something else on the host listens on. A written port is refused in the same
place when another server has it.

Notebooks go through the same code with `notebook.port_range`. Their driver's own `freePort`,
and the lock it needed between choosing a port and registering the server, go.

The range of services is a constant. It is below the ports the operating system gives to
outgoing connections (from 32768 on Linux, 49152 on macOS): one of those could be taken while
the model loads.

**The form** leaves Port empty and says that Piper chooses then. TorchServe reads its port from a
config file only, so its template keeps 8080.

## Limits

- A program outside Piper that takes a written port, or a chosen one before the service listens,
  is not detected. The service then ends with its own message.
- Notebooks and services have a `Runtime` each and do not see each other's ports before somebody
  listens. A `run.port` written inside `notebook.port_range`, or a `notebook.port_range` moved into
  20000-29999, can meet there.
- A chosen port may differ after a restart of the service. Piper's own address of the service does
  not; a program that calls `127.0.0.1:<port>` directly needs a written port.

## Tree nodes changed

- L1: [serving](../architecture/components.md#serving), what a service is given and who chooses the port.
- L2: [serving](../playbooks/backend/serving.md),
  [runtime-drivers](../playbooks/backend/runtime-drivers.md) (the rule on ports, moved from
  [notebooks](../playbooks/backend/notebooks.md)); README "Model serving".

## State: new or changed owners

None. `hostserver.Runtime` already had every active server with its port, and the engine keeps it
with the workload. The endpoint is stored as before, from what `Deploy` returns.

## Interfaces changed

- ModelService: `run.port` may be left out. A manifest that has it works as before.
- The environment of a service workload: `PIPER_SERVICE_PORT`.
- `hostserver.New` takes the range; `Runtime.Start` returns the server, and hands it to `prepare`.

## Interactions with existing features

- Recovery: a server found at startup has its port again, from the engine.
- Restart, a replacing deploy and `on_success.deploy`: the old service has ended before the new one
  starts, so it gets its written port again.
- `options.env` naming the same variable: as for `PIPER_SERVICE_NAME`.
- Remote Member: its own driver chooses.
- Scoping, deletion, status, retention, roles, storage: not touched.

## Conflicts with principles and ADRs

None. One value has one holder, and one place chooses ports on a host (P5: the notebook driver's
copy goes).

## Alternatives

- Asking whether the port is free before a start: two services that load a model at the same time
  both pass.
- Letting the operating system choose (port 0): it gives a port of the outgoing range.
- Only a help text on the Port field: the value is still written twice, and by everybody as 8000.

## Test plan

- `hostserver`: two servers without a port get different ones, also at the same time, before either
  listens and after a recovery; a written port of an active server is refused and free after its end.
- The service driver: the program and the endpoint get the chosen port. k8s: 8000 in the container,
  the Service, the Ingress and the environment.
- The reproduction above, on a real baremetal server.
