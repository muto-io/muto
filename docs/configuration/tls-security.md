# Security Configuration

What Muto actually does for transport security and access control today, and what it deliberately doesn't do yet.

## Overview

Muto has no TLS or mTLS layer of its own, no admission webhooks, and no cert-manager integration - the code reads no TLS, mTLS, RBAC or webhook setting, and the Helm chart (`deploy/helm/muto/`) ships no webhook service, no TLS secret mount, and no `Certificate`/`Issuer` resources. The security surface that does exist is narrower:

- **Kubernetes RBAC** - real, via static Helm-templated manifests.
- **Metrics endpoint** - plain HTTP, no TLS, no authentication.
- **CloudFoundry API calls** - whatever TLS the `CF_API_URL` endpoint itself provides; no app-level TLS configuration.
- **Message bus connections** - none from Muto itself; your agents make them. Muto's optional Go packages for NATS and Kafka support TLS, and refuse to send a password without it unless told to (see [Message Bus Setup](./message-bus-setup.md#using-mutos-go-packages-in-an-agent)).

If you need TLS between components, it has to come from outside Muto: a service mesh, an Ingress/Gateway TLS termination point, or NetworkPolicy-based network isolation.

## Kubernetes RBAC

The Helm chart creates a `ServiceAccount`, `ClusterRole`, and `ClusterRoleBinding` for the operator, controlled by two values:

```yaml
serviceAccount:
  create: true
rbac:
  create: true
```

The granted permissions (`deploy/helm/muto/templates/clusterrole.yaml`):

| API group | Resources | Verbs |
|---|---|---|
| `muto.io` | `tenants`, `agentjobs`, `agentfleets` | get, list, watch, create, update, patch, delete |
| `muto.io` | `tenants/status`, `agentjobs/status`, `agentfleets/status` | update, patch |
| `""` (core) | `namespaces` | get, list, watch, create, update, patch |
| `""` (core) | `pods` | get, list, watch, create, update, patch, delete |
| `""` (core) | `serviceaccounts` | get, list, watch, create, update, patch |
| `rbac.authorization.k8s.io` | `roles`, `rolebindings` | get, list, watch, create, update, patch, delete |
| `apps` | `statefulsets` | get, list, watch, create, update, patch, delete |

These apply in every namespace, so protect the operator's `ServiceAccount` accordingly. The operator doesn't use the permissions for `serviceaccounts`, `roles`, `rolebindings` and `statefulsets`: it creates no per-tenant RBAC and no message bus. It has none for `secrets`, `services` and `deployments`, which is one reason why [dedicated A2A gateways](./multi-tenant-setup.md#a2a-gateway) don't work.

For leader election, the chart also creates a `Role` and `RoleBinding` in the release namespace (`deploy/helm/muto/templates/leader-election-rbac.yaml`):

| API group | Resources | Verbs |
|---|---|---|
| `coordination.k8s.io` | `leases` | get, create, update |
| core (`""`) | `events` | create, patch |

Without the `leases` permission the operator never becomes leader and reconciles nothing, although its health probes still pass.

Set `rbac.create: false` only if you manage these bindings yourself outside the chart; the operator will fail to reconcile anything without equivalent permissions in place.

## Metrics Endpoint Exposure

The Prometheus `/metrics` endpoint (`MUTO_METRICS_BIND_ADDRESS`, default `:8080`) is plain HTTP with no authentication - this is a known limitation, not a configuration gap (see [Monitoring and Observability](../operations/monitoring-observability.md)). Restrict access with a `NetworkPolicy`:

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: restrict-metrics
  namespace: muto-system
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/name: muto
  policyTypes:
  - Ingress
  ingress:
  - from:
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: monitoring   # the namespace of your Prometheus
    ports:
    - protocol: TCP
      port: 8080
```

This needs a network plugin that supports network policies.

## Secrets

Muto reads CF credentials (`CF_API_URL`, `CF_USERNAME`, `CF_PASSWORD`) as plain environment variables - it doesn't fetch them from Vault or any secret backend itself. If the operator runs on Kubernetes, source them from a `Secret` rather than inlining them in a Deployment manifest:

```bash
kubectl create secret generic muto-cf-credentials \
  --from-literal=username=muto-service \
  --from-literal=password='secure-password' \
  -n muto-system
```

In a Deployment you write yourself, refer to it like this:

```yaml
env:
- name: CF_USERNAME
  valueFrom:
    secretKeyRef:
      name: muto-cf-credentials
      key: username
- name: CF_PASSWORD
  valueFrom:
    secretKeyRef:
      name: muto-cf-credentials
      key: password
```

The Helm chart can't do this: its `env` values are plain strings, which end up in the Deployment and in Helm's release data. Leave `env.CF_USERNAME` and `env.CF_PASSWORD` empty, and add the references to the installed Deployment:

```bash
kubectl set env deployment/muto-operator -n muto-system \
  --from=secret/muto-cf-credentials --prefix=CF_
```

With `MUTO_PLATFORM=cf`, the operator may restart until the credentials are there. Check them again after a `helm upgrade`.

If the operator runs on CloudFoundry, set them with `cf set-env` instead of in the manifest.

An external secret manager (Vault, External Secrets Operator, etc.) can populate that same `Secret` - Muto itself has no opinion on how the `Secret` gets its values, it just reads them as env vars like any other.

## Known Limitations

- No admission webhooks (validating or mutating) exist. The API server checks resources against the CRD schemas only; anything else, such as a job in the wrong namespace, is accepted and then not run.
- No mTLS for agents. The operator doesn't connect to them, and connections between agents are up to your images.
- No cert-manager integration or certificate rotation - there's nothing issuing certificates to rotate.
- The metrics endpoint has no TLS or authentication; network-level restriction is the only mitigation today.

## See Also

- [Monitoring and Observability](../operations/monitoring-observability.md) - metrics endpoint exposure and its known limitations
- [Environment Variables](./environment-variables.md) - Core and platform configuration variables
- [Multi-Tenant Setup](./multi-tenant-setup.md) - what separates tenants, and what you add yourself
- [Message Bus Setup](./message-bus-setup.md) - running a message bus for your agents
