# Install a Home alone

A Home without a runtime: the UI, the users and the API, and nothing that runs
workloads. Every project belongs to a [Member](../k8s-member/README.md). Take it when the
UI should live apart from the places that run things; otherwise
[`../k8s`](../k8s/README.md), which runs projects itself, can take Members too.

## 1. A token for the first Member

A Home alone starts only with a Member to expect. `gpu` is the Member's id, which you
choose:

```bash
TOKEN=$(docker run --rm ghcr.io/loykin/piper:latest member token)
kubectl create namespace piper --save-config
kubectl -n piper create secret generic piper-home-members --save-config \
  --from-literal=members="{\"gpu\":\"$TOKEN\"}"
```

## 2. The Home

```bash
kubectl apply -k deploy/k8s-home
kubectl -n piper rollout status deployment/piper-server
kubectl -n piper port-forward service/piper-server 8080:8080
```

Open <http://localhost:8080> and create the administrator. The Home needs no permission in
the cluster. Its database and generated keys are in the volume `piper-server-data`; back
that up.

## 3. The Member

Go on with [step 2 of Add a Member](../k8s-member/README.md#2-on-the-member), in the same
shell: on Kubernetes, or on a
[Docker or bare-metal host](../k8s-member/README.md#a-docker-or-bare-metal-host-as-a-member).
A project can be created once a Member is connected. More Members are added
[in the same way](../k8s-member/README.md#later).

## On a host

Without Kubernetes, the same Home is one program and this file. The token is made with
`piper member token`:

```yaml
version: 4
deployment:
  mode: home
home:
  id: piper-home
  tunnel_addr: ":9090"
server:
  http_addr: ":8080"
  data_dir: ./piper-data
```

```bash
PIPER_HOME_MEMBERS="{\"gpu\":\"$TOKEN\"}" piper --config piper.yaml server
```
