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
kubectl apply -k deploy/k8s
kubectl -n piper rollout status deployment/piper-server
kubectl -n piper port-forward service/piper-server 8080:8080
```

Open <http://localhost:8080>. The first browser visit guides you through creating
the initial administrator. The cluster needs a default StorageClass for the volume.

The server generates its keys into its volume, `piper-server-data`, at the first
start: the authentication signing key, the credential-encryption key, the
`workload_key` that signs the per-project tokens pods present to Piper's
`/store` endpoint (every pipeline Job reaches the artifact store through it,
whatever the backend), and the `metrics_token` that `/metrics` accepts as a
bearer token. Back up that PVC. Losing the authentication key invalidates sessions,
losing the encryption key makes stored credentials unreadable, and another
`workload_key` invalidates every project token.

To manage the keys yourself, create the Secret `piper-server-secrets` of
`server-secret.example.yaml` before the first start. An installation that has the
Secret keeps using it; back it up with the PVC.

The base deployment uses Piper's built-in file artifact store. For shared
production workloads, configure an S3-compatible store using
`storage-secret.example.yaml`, or deploy the optional `seaweedfs.yaml`. An
installation that already has data moves it
[as below](#move-from-the-built-in-store-to-s3).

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

## Move from the built-in store to S3

A key in the bucket is the file's path under `store/` on the volume, and the
database holds no store address, so moving is a copy. Give each installation a
bucket of its own: keys start with the project's name, and two installations may
both have a project `default`.

1. Wait until no run is active, then stop the server. Services and notebooks
   keep running.

   ```bash
   kubectl -n piper scale deployment/piper-server --replicas=0
   ```

2. Copy `storage-secret.example.yaml` to `storage-secret.yaml`, fill it in and
   apply it. Without an S3 of your own, also apply `seaweedfs.yaml`, which makes
   the bucket.

   ```bash
   kubectl apply -f deploy/k8s/storage-secret.yaml -f deploy/k8s/seaweedfs.yaml
   kubectl -n piper wait --for=condition=complete job/piper-seaweedfs-bucket-setup --timeout=5m
   ```

3. Copy the files. The log ends with the number of files on the volume and in
   the bucket; they must be equal.

   ```bash
   kubectl apply -f deploy/k8s/store-copy.yaml
   kubectl -n piper wait --for=condition=complete job/piper-store-copy --timeout=1h
   kubectl -n piper logs job/piper-store-copy --tail=2
   ```

4. Start the server. **Settings** shows `S3`, and **Files** the same
   folders as before.

   ```bash
   kubectl -n piper scale deployment/piper-server --replicas=1
   ```

Keep the `piper-server-data` PVC: the databases are on it. The files on it are
no longer read; `store/` can be deleted once you trust the copy. A file's
modified time becomes the time of the copy.

SeaweedFS keeps listing a folder for about two minutes after its last file is
deleted, so **Files** shows it, empty, until then.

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
