# Shape a pod with `pod_template`

> Files: [`pod-template.yaml`](../../examples/guide/pod-template.yaml),
> [`pod-template-notebook.yaml`](../../examples/guide/pod-template-notebook.yaml),
> [`pod-template-service.yaml`](../../examples/guide/pod-template-service.yaml)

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
- `image_pull_policy` and `resources` of `driver.k8s` replace the template's when
  they are given.
- `env` has the template's entries and Piper's. Of a name in both, Piper's wins.
- A Job ends when all its containers do, so a sidecar of a step must end by itself.
  Kubernetes ends one that is an init container with `restartPolicy: Always`.

## Defaults of a pipeline

`spec.defaults.driver.k8s.pod_template` is for every step without a template of its
own. A step's template replaces it whole; the two are not merged.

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
