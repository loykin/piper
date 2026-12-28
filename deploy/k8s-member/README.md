# Add a Member: run projects on another cluster or host

One Piper, the **Home**, has the UI, the users and the API. A **Member** is a Piper
that runs the workloads of its own projects somewhere else: another Kubernetes cluster,
another namespace, a GPU server. You need this only for a second place to run things;
[`../k8s`](../k8s/README.md) alone is a complete installation.

```text
browser ──> Home (piper) <── the Member dials the Home, port 9090 ── Member (piper-member)
             │                                                        │
             └─ its own projects                                      └─ its own projects
```

The Member opens the connection, so its cluster needs no address the Home can reach.
A project belongs to one Member, chosen when it is created, for good.

## 1. On the Home

With a [Home alone](../k8s-home/README.md), this step is done when it is installed.

Install [`../k8s`](../k8s/README.md) first and create the administrator. Then make a
token for the Member and give it to the Home. `gpu` is the Member's id, which you choose:

```bash
TOKEN=$(kubectl -n piper exec deploy/piper-server -- /piper member token)
kubectl -n piper create secret generic piper-home-members --save-config \
  --from-literal=members="{\"gpu\":\"$TOKEN\"}"
```

Uncomment the `home:` block at the end of [`../k8s/piper.yaml`](../k8s/piper.yaml) and apply:

```bash
kubectl apply -k deploy/k8s
kubectl -n piper rollout status deployment/piper-server
```

## 2. On the Member

Edit [`piper.yaml`](piper.yaml):

| Key | Value |
|---|---|
| `deployment.member_id` | the id from step 1 |
| `home.id` | the Home's `home.id` |
| `home.url` | the address of the Home's `piper-tunnel` Service, see [below](#reach-the-home-from-another-cluster). The one in the file is right when both are in the same cluster |

With `kubectl` pointed at the Member's cluster, in the shell that still has `TOKEN`:

```bash
kubectl create namespace piper-member --save-config
kubectl -n piper-member create secret generic piper-member-token --from-literal=token="$TOKEN"
kubectl apply -k deploy/k8s-member
kubectl -n piper-member rollout status deployment/piper-server
```

The Member has a namespace of its own, so it can also run beside the Home.

## 3. Check

```bash
kubectl -n piper-member logs deployment/piper-server | grep "member tunnel"
```

`member tunnel enrolled` means connected. In the UI the Member is listed under
**Federation Members**, and **Owner Member** on the New Project page offers it. Runs,
notebooks and services of a project created there run in the Member's cluster. A manifest
that names a namespace (`driver.k8s.namespace`) names the Member's, `piper-member`.

`member tunnel disconnected, reconnecting` says why in `err`; the Member tries again
every 5 seconds. The usual causes are an address or port that cannot be reached, and an
id or token that differs between the two.

## Reach the Home from another cluster

`piper-tunnel` is cluster-internal. Give the Member an address that leads to its port
9090 and keeps the TLS connection whole:

- a load balancer: `kubectl -n piper patch service piper-tunnel -p '{"spec":{"type":"LoadBalancer"}}'`,
  then `home.url: https://<its address>:9090`;
- a node port, in the same way with `NodePort`;
- an ingress controller in TLS **passthrough** mode. One that ends TLS does not work with this setup.

There is no certificate to create. The Home makes one, and the token proves both sides to
each other without being sent. To verify the Home's certificate as well, or to run behind a
proxy that ends TLS, see the federation examples in
[`config/piper.yaml`](../../config/piper.yaml).

## A Docker or bare-metal host as a Member

Do step 1 with an id for the host. On the host, write `piper.yaml` and start Piper:

```yaml
version: 4
deployment:
  mode: member
  member_id: gpu-server
home:
  id: piper-home
  url: https://home.example.com:9090
server:
  data_dir: ./piper-data
runtime:
  type: baremetal
```

```bash
PIPER_HOME_ENROLLMENT_TOKEN="$TOKEN" piper --config piper.yaml server
```

For `type: docker`, add the `runtime` keys of the Docker example in
[`config/piper.yaml`](../../config/piper.yaml). On bare metal, workloads run as the user
that starts Piper. Notebooks and services outlive a restart of Piper; under systemd that
needs `KillMode=process` in the unit.

## Later

- **Another Member:** the Secret holds all of them, so replace it with every id, then
  restart the Home. A Member of the same cluster needs a namespace of its own:
  copy this folder and change `piper-member` in it.

  ```bash
  kubectl -n piper create secret generic piper-home-members --dry-run=client -o yaml \
    --from-literal=members='{"gpu":"<token>","gpu-server":"<token>"}' | kubectl apply -f -
  kubectl -n piper rollout restart deployment/piper-server
  ```

- **Backup:** the Member keeps its database, artifacts and generated keys in the volume
  `piper-server-data` of its namespace. The Home has no copy of them. For an S3-compatible
  store create the Secret `piper-storage` there, as [`../k8s`](../k8s/README.md) describes;
  a Member never shares the Home's bucket.
- **Upgrade:** use the same image for the Home and its Members, and upgrade them together.
- **Remove:** delete the Member's projects in the UI first. When a Member is gone, its
  projects cannot be opened or deleted.
