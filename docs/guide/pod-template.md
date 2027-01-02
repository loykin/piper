# Shape a pod with `pod_template`

> Files: [`pod-template.yaml`](../../examples/guide/pod-template.yaml),
> [`pod-template-notebook.yaml`](../../examples/guide/pod-template-notebook.yaml),
> [`pod-template-service.yaml`](../../examples/guide/pod-template-service.yaml),
> [`pod-template-server.yaml`](../../examples/guide/pod-template-server.yaml)

On Kubernetes, `driver.k8s.pod_template` is a standard Kubernetes pod template.
Piper starts the pod from it and puts its own fields on top. Pipeline steps,
notebooks and services all have it.

`driver.k8s` has fields for the usual: `image`, `namespace`, `image_pull_policy`
and `resources` (`cpu`, `memory`, `gpu`). Use the template for the rest:

```yaml
      driver:
        k8s:
          pod_template:
            spec:
              nodeSelector:
                kubernetes.io/os: linux
              initContainers:
                - name: seed
                  image: python:3.12-slim
                  command: ["sh", "-c", "echo seeded > /data/seed.txt"]
                  volumeMounts:
                    - name: data
                      mountPath: /data
              containers:
                - name: step
                  env:
                    - name: REGION
                      value: eu
                  volumeMounts:
                    - name: data
                      mountPath: /data
              volumes:
                - name: data
                  emptyDir: {}
```

## The container's name

To add to Piper's own container, name it as Piper does. Any other name is a sidecar
and needs its own image.

| Workload | Container |
|---|---|
| Pipeline step | `step` |
| Notebook | `notebook` |
| Service | `serving` |

A pod that has only a `nodeSelector` or `tolerations` needs no `containers`.

## What Piper sets

- Piper sets the image, the command, its labels, and its own volumes and mounts.
- `image_pull_policy` of `driver.k8s` replaces the template's when it is given.
- Each of `cpu`, `memory` and `gpu` in `driver.k8s.resources` is the container's
  request and limit when it is given. What the template asks for besides stays.
- `env` has the template's entries and Piper's. Of a name in both, Piper's wins.
- A Job ends when all its containers do, so a sidecar of a step must end by itself.
  Kubernetes ends one that is an init container with `restartPolicy: Always`.

## A GPU of another vendor

`driver.k8s.resources.gpu` asks for `nvidia.com/gpu`. Any other device has the name
that the plugin in the cluster gives it, such as `amd.com/gpu`. Ask for it in the
template, under `resources.limits` of Piper's container. `driver.k8s.resources` can
still say the CPU and memory.

## Defaults

Say what all pods share once, and only what differs where it differs. Each of these
goes on top of the one before:

1. `runtime.pod_template` in the server's configuration, for every step, notebook,
   service and TensorBoard. Each Member has its own.
2. `spec.defaults.driver.k8s.pod_template` of a pipeline, for its steps.
3. The `pod_template` of the step, notebook or service.

```yaml
# config/piper.yaml
runtime:
  type: k8s
  pod_template:
    spec:
      nodeSelector: {pool: piper, zone: a}
      tolerations:
        - {key: piper, operator: Exists, effect: NoSchedule}
```

A step with `nodeSelector: {zone: b}` then runs on `pool: piper, zone: b`, and keeps
the toleration.

| Field | On top of a default |
|---|---|
| `labels`, `annotations`, `nodeSelector` | merged by key |
| `tolerations` | added |
| `volumes`, `imagePullSecrets` | merged by name; one of the same name is replaced |
| `containers`, `initContainers` | merged by name, then by field; `env` by name, `volumeMounts` by path |
| anything else, such as `affinity` | replaced whole |

To drop a default, write the field empty: `nodeSelector: {}` or `tolerations: []`.
A plain true or false, such as `hostNetwork`, can be turned on but not off again.

The server's default holds no `containers` and no `restartPolicy`. It is a default,
not a limit: anyone who may write a template can change it. To keep pods on certain
nodes, use the cluster's own rules for the namespace. Changing it applies to pods
started afterwards.

## What is refused

A `hostPath` volume, and a Secret whose name starts with `piper-`: those hold Piper's
own keys. Kubernetes checks the rest, and its answer is the reason of the failed step
or service. An unknown field in the template is ignored, not refused, so check the
spelling when something has no effect.

## A volume for shared memory

PyTorch data loaders need more `/dev/shm` than a pod has:

```yaml
          containers:
            - name: notebook
              env:
                - name: REGION
                  value: eu
              volumeMounts:
                - name: shm
                  mountPath: /dev/shm
          volumes:
            - name: shm
              emptyDir:
                medium: Memory
                sizeLimit: 256Mi
```

To reach a service from outside the cluster, see `service_template` and
`ingress_template` in the
[README](../../README.md#reach-a-service-from-outside-the-cluster).
