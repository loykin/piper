# Expose a k8s service with the user's own Service and Ingress

> Status: Implemented

## Problem

On k8s a deployed service gets a ClusterIP Service, so programs in the same cluster can
call it. To let anything outside call it, someone needs `kubectl`: Piper takes no word on
the Service it creates (`localdriver/k8s/driver.go` `Deploy`), a change made to it by hand
is overwritten or deleted by the next deploy, and an Ingress has to be made beside it.
Piper's own proxy (`/services/predict/…`) is for looking at a service, not for its
callers: it needs a Piper sign-in and carries every request through the server.

How to expose a service differs per cluster (MetalLB, NodePort, a cloud balancer, an
ingress controller and its domain), so Piper must not choose or model it.

## Non-goals

- Fields or form inputs for a type, an IP pool, a domain or a certificate.
- Any other kind of object (see Alternatives). Gateway API routes can follow the same rule
  when someone needs them.
- Showing the external address, or watching it. The user wrote the host, or pins the IP
  or port in the template.
- Authentication at that address. Piper's sign-in is not in front of it.
- baremetal and docker, notebooks, pipeline steps.

## Design

Two optional fields of a ModelService, beside `pod_template`:

```yaml
driver:
  k8s:
    image: ghcr.io/acme/price:1
    namespace: piper
    service_template:
      metadata:
        annotations: { metallb.universe.tf/loadBalancerIPs: 10.0.0.20 }
      spec:
        type: LoadBalancer
    ingress_template:
      metadata:
        annotations: { cert-manager.io/cluster-issuer: letsencrypt }
      spec:
        ingressClassName: nginx
        tls: [{ hosts: [price.example.com], secretName: price-tls }]
        rules: [{ host: price.example.com }]
```

One rule, the one `pod_template` has: **the template is the user's start, and Piper sets
what makes the object this service's.** Whatever the cluster thinks of the rest is the
cluster's answer; Piper passes it on as the deploy's failure reason.

| | Piper sets | The user may write |
|---|---|---|
| both | `name` (`<project>--<service>`), `namespace`, Piper's labels and annotations, owner | other `labels` and `annotations` |
| Service | `selector`; a port `run.port`; every port's target | the rest of `spec`, more `ports` (each leads to `run.port`), `nodePort` |
| Ingress | every backend: this service's Service, at `run.port` | the rest of `spec`: class, TLS, hosts, paths |

A rule without paths gets `/` (`Prefix`); an Ingress without rules gets a default backend.
Without `service_template` the Service is what it is today. Without `ingress_template`
there is no Ingress.

**Refused, not ignored.** A field Piper sets, written in a template, is an error that says
so: a value silently replaced is a hidden rule. Templates are decoded strictly. Also refused:

- a Service of type `ExternalName`, or with `externalIPs`: the first sends Piper's proxy
  to an address of the user's choice, the second lets a namespace take over traffic to
  any IP (CVE-2020-8554);
- an Ingress `tls.secretName` that starts with `piper-`, as in `pod_template`.

**Stop waits for the address to be gone.** A redeploy and a Restart are Stop, then Deploy.
A LoadBalancer Service carries a finalizer, and so may an Ingress: deleted, it stays until
its controller has cleaned up. Deploy must not meet that object. So the k8s driver's Stop deletes the Service and the Ingress first and
waits until they are gone, before it deletes the Deployment and reports `stopped`; it
waits at most a minute. Past that Stop fails with the object's name and the row stays as
it was, though its address may already be gone; the user stops it again. The wait is
outside `observeMu`, so other services keep being observed. A ClusterIP Service is gone at once.

**The Service owns the Ingress.** Stop deletes one object, the Service, in the foreground;
Kubernetes deletes the Ingress and then the Service. Piper never deletes an Ingress, so
an account that may not create one can still stop and delete the service that asked for
it. (On k3s both were gone in 0.4 s, the balancer's finalizer included.)

Deploy creates the Service and the Ingress before the Deployment. Observe reports what has
a Deployment, and would replace the reason of an object the cluster refused.

## Tree nodes changed

- L1: [serving](../architecture/components.md#serving): what the k8s driver owns grows by
  one Ingress per service.
- L2: [manifests](../playbooks/backend/manifests.md) (the two fields, strict decoding, the
  refusals), [serving](../playbooks/backend/serving.md) (who sets what, the order in Stop).
- README "Model serving" and `deploy/k8s/README.md`: how to expose a service, the
  permission, and what it opens.

## State: new or changed owners

| State | Owner | Parent and name | Readers |
|---|---|---|---|
| Ingress `<project>--<service>` | serving, k8s driver only | the service; same name and labels as its Service | none |

No table, column or config key. The templates live in `services.yaml`, stored as sent
([ADR 0012](../decisions/0012-definitions-are-returned-as-stored.md)).

## Interfaces changed

- [contract-manifest](../architecture/components.md#contract-manifest): two fields on
  `driver.k8s`. That type is shared with steps and notebooks, so `Pipeline.Validate` and
  `Notebook.Validate` refuse them.
- [contract-runtime-driver](../architecture/components.md#contract-runtime-driver): none.
  `Stop` already promises that the deployment has ended when it returns.

## Interactions with existing features

- [x] Project scoping: the object names carry the project, and an Ingress can only lead to
  its own service, also in a namespace that projects share.
- [x] Deletion / cascade: Stop is the only way a service ends, project delete included.
  Deleting a project with load balancers therefore takes as long as their cleanup.
- [x] Status machines: unchanged. `running` still means the container answered; it says
  nothing about the external address.
- [x] Runtimes: k8s only. Nothing to recover after a server restart: Piper does not watch
  these objects.
- [x] Retention: nothing grows.
- [x] Auth / roles: see Security.
- [x] Storage backend: not touched.
- [x] Remote Member: the Member that owns the project validates and creates them.

## Security

Every project of an installation acts through Piper's one service account, so a template
gives a project member what that account may do.

- **Service.** The account may already create Services. A member can now open a NodePort or
  a load balancer. A cluster admin who does not want that sets `services.nodeports: 0` and
  `services.loadbalancers: 0` in the namespace's ResourceQuota.
- **Ingress is off until the admin allows it.** `deploy/k8s/rbac.yaml` does not get the
  rule; `deploy/k8s/README.md` shows it (`networking.k8s.io` `ingresses`: `create`). Until then the deploy fails with the cluster's "forbidden". The reason: whoever can
  create an Ingress can claim any host the controller serves, **Piper's own included**, and
  a page under Piper's host receives the session cookies of whoever opens it. Hosts are
  limited by the cluster's admission policy, not by Piper; the README says so next to the
  rule.
- The address is open to whoever can reach it. The README says that the model server or
  the ingress must authenticate its callers.

## Conflicts with principles and ADRs

None. The user's object is passed through and no exposure method is modelled (ADR 0003's
reasoning, applied to networking). Deploy's paths that updated an old Service and
Deployment are gone: after a Stop that waits there is nothing to update.

## Alternatives

- **One list of manifests.** Argo Workflows' `resource` template and the `extraObjects` of
  Helm charts take whole objects, with the user's names and links. Here they are overlays
  on Piper's objects; a list item `kind: Service` that does not create a Service would be a
  hidden rule. Operators that own the object use a field per object (Grafana Operator's
  `service` and `ingress`, ECK's `http.service`).
- **Any kind of object.** Through the shared service account a member could create a Pod
  that mounts another project's Secret. Argo runs a workflow under an account chosen for
  it. Kubeflow Pipelines had the same feature (`ResourceOp`) and did not carry it into v2.
- **An installation-wide setting,** as KServe has for its ingress: Piper would model
  domains and controllers, and a service could not differ.
- **Keeping the Service across a redeploy,** so an address nobody pinned survives: Stop
  would have to know whether a Deploy follows, a second meaning for one call. Pin the
  address, or use an Ingress, whose host does not change.
- **Piper deletes the Ingress itself.** It then needs that permission to stop a service whose
  Ingress was refused, and the service could not be removed without it.

## Limits

- An address the cluster picked (an unpinned balancer IP or NodePort) changes on every
  redeploy and Restart.
- The service cannot be reached during that time, as today.

## Test plan

- Manifest: strict decoding, each refusal, the fields refused on steps and notebooks,
  stored YAML returned unchanged.
- Driver, fake client: what Piper sets on top of a template; Service unchanged without
  one; Stop waits for an object with a finalizer, fails after the limit, and never asks to
  delete an Ingress.
- On a real cluster: a pinned NodePort and an Ingress answer from outside; a
  LoadBalancer Service survives Restart and redeploy; removing the template removes the
  Ingress; delete leaves nothing; an account without the Ingress rule gives a readable reason.

## Rollout notes

No migration. Services deployed before have neither field and behave as now.
