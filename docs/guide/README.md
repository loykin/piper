# User guide

How to use one feature of Piper each. The [README](../../README.md) has the
installation and the first run.

| Guide | Use it to |
|---|---|
| [prepare](prepare.md) | Install packages or do other work before a step, a notebook or a service starts |
| [parameters](parameters.md) | Describe a pipeline's parameters and refuse wrong values before a run starts |
| [metrics](metrics.md) | Say what a pipeline's metrics mean, and compare runs by several at once |
| [metric-stores](metric-stores.md) | Keep metrics in ClickHouse, Elasticsearch, OpenSearch or InfluxDB, in a table or index of yours |
| [tables](tables.md) | Draw a CSV file of every run: by category, over time, as a histogram |
| [pod-template](pod-template.md) | Give a pod volumes, init containers, node selectors, sidecars |
| [secrets](secrets.md) | Hand a password or a token to a workload without writing it in a manifest |
| [alerts](alerts.md) | Get a message when a run fails or a metric is out of range |
| [retention](retention.md) | Delete old runs, keep the ones that matter, and free the disk or the bucket |

The manifests in these pages are part of files in
[`examples/guide`](../../examples/guide), and CI runs those files: on bare metal
in `examples/guide_e2e_test.go`, on Kubernetes in `TestK8sE2E_Guide`.
