# Kubernetes deployment

This deployment runs a single Piper server with an in-process Kubernetes
runtime. Pipeline Jobs, Notebook StatefulSets, and Serving Deployments are all
created, reconciled, recovered, and canceled directly through the in-cluster
Kubernetes API — there is no worker tunnel and no separate worker process.

To run projects on another cluster or host from the same UI, install this first
and then add a Member: [`../k8s-member`](../k8s-member/README.md). For a UI that runs
nothing itself, install [`../k8s-home`](../k8s-home/README.md) instead.

## Install

The published image is `ghcr.io/loykin/piper:latest`, the newest release. Put a
version (`v0.0.1`) in `server.yaml` for an installation you keep: the pods Piper
starts use the same version by themselves. For an image you built, put its name in
`server.yaml` and in `runtime.pipeline_runner.image` of `piper.yaml`.

```bash
./deploy/k8s/install.sh
kubectl -n piper port-forward service/piper-server 8080:8080
```

Open <http://localhost:8080>. The first browser visit guides you through creating
the initial administrator.

The installer creates `piper-server-secrets` once and reuses it on later runs.
It contains the authentication signing key, the credential-encryption key, the
`workload_key` that signs the per-project tokens pods present to Piper's
`/store` endpoint (every pipeline Job reaches the artifact store through it,
whatever the backend), and the `metrics_token` that `/metrics` accepts as a
bearer token. Rotating `workload_key` invalidates every project token.
Back up that Secret and the `piper-server-data` PVC together. Losing or rotating
the authentication key invalidates sessions; losing the encryption key makes
stored credentials unreadable.

To manage secrets yourself, create `piper-server-secrets` with the four keys shown
in `server-secret.example.yaml`, then run:

```bash
kubectl apply -k deploy/k8s
```

The base deployment uses Piper's built-in file artifact store. For shared
production workloads, configure an S3-compatible store using
`storage-secret.example.yaml`, or deploy the optional `seaweedfs.yaml`.

The server runs two listeners. `piper-server` (port 8080, `server.http_addr`)
serves the UI and API. `piper-workload` (port 8081, `runtime.workload_addr`)
serves only `/store`, `/metrics` and `/health`; `runtime.workload_url` points
pods at it, so the address a workload is given carries no `/api`. Prometheus
scrapes `/metrics` on either port with `metrics_token`. Both Services are
cluster-internal. Expose only `piper-server` through your ingress or load
balancer, with TLS in production; keep `piper-workload` internal. SQLite and the included PVC intentionally use
one server replica; use PostgreSQL and an appropriate availability design before
scaling the control plane.

A third Service, `piper-tunnel` (port 9090), is for Members; nothing listens there
until you add one.

Edit `piper.yaml` for non-secret server and runtime settings. Kustomize hashes the
generated ConfigMap name, so changing that file triggers a Deployment rollout.

## Let services have an Ingress

A ModelService can ask for an Ingress with `driver.k8s.ingress_template`. The
Role in `rbac.yaml` does not allow it, so such a deploy fails with the cluster's
"forbidden". To allow it, add this rule to the Role:

```yaml
  - apiGroups: ["networking.k8s.io"]
    resources: ["ingresses"]
    verbs: ["create"]
```

The Ingress belongs to the service's Service and is deleted with it, so Piper
needs no more than `create`. A cluster that enforces permissions on owner
references, as OpenShift does, also wants `update` on `services/finalizers`.

**This lets every project member claim any host your ingress controller serves,
Piper's own included.** A page under Piper's host receives the session cookies
of whoever opens it. Piper does not limit the hosts. Before you add the rule,
limit them with an admission policy, and keep Piper's own host out.
