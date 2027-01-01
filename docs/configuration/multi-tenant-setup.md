# Multi-Tenant Setup and Configuration

What the `Tenant` custom resource actually provisions today, and what you still have to set up yourself.

## Overview

A `Tenant` is a cluster-scoped CRD (`muto.io/v1alpha1`, kind `Tenant`). Creating one gets you exactly one thing from the `TenantReconciler`: a Kubernetes namespace (created if it doesn't exist, labeled `muto.io/tenant: <tenant-name>`).

Everything else commonly associated with "multi-tenancy" - resource quotas, network policies, per-tenant RBAC, storage isolation, a message bus - is **not** created or enforced by Muto. If you need those, you apply standard Kubernetes objects against the namespace yourself; see [What You Still Have to Set Up](#what-you-still-have-to-set-up-yourself) below.

## The Tenant Resource

The real `TenantSpec` (`platform/k8s/types/v1alpha1/tenant_types.go`) has three fields:

```yaml
apiVersion: muto.io/v1alpha1
kind: Tenant
metadata:
  name: customer-acme
spec:
  # Required. Namespace the reconciler creates/uses for this tenant's agent pods.
  namespace: tenant-acme

  # Required: shared or dedicated. Accepted but not acted on.
  isolationTier: shared

  # Always set this: without it, the Tenant never becomes ready.
  messageBus:
    # Required: nats, kafka or a2a. nats and kafka are accepted but not acted on.
    type: nats
```

- `isolationTier: dedicated` gives a tenant no isolation that `shared` doesn't. On CloudFoundry, isolation is set for the whole operator, see [below](#cloudfoundry-isolation).
- `messageBus.type: a2a` makes agent Pods refer to a gateway and a Secret that you have to provide; see [A2A tenants](../api-reference/crd-types.md#a2a-tenants).
- `messageBus.dedicated` is ignored for `nats` and `kafka`, and must not be `true` with `a2a`.

There is no `displayName`, `adminEmail`, `platform`, `quotas`, `isolation`, or `networkPolicies` field. `kubectl apply` rejects a manifest with unknown fields; other clients may have them silently dropped.

```bash
kubectl apply -f tenant-acme.yaml

# Check status - the only status field is `ready`
kubectl get tenant customer-acme -o jsonpath='{.status.ready}'

# Namespace gets created with a tenant label
kubectl get namespace tenant-acme --show-labels
```

The operator accepts any namespace, including one that already exists or that another Tenant uses, and it doesn't label an existing one. Let only administrators create or change Tenants, and give each its own namespace.

## What the Reconciler Does on Create

1. Creates the namespace in `spec.namespace` if it doesn't already exist.
2. Sets `status.ready: true`.

## What the Reconciler Does on Delete

Nothing: deleting a Tenant does **not** delete its namespace or anything in it. To remove a tenant completely, start with its jobs, while the operator is running:

```bash
kubectl delete agentjobs --all -n tenant-acme
kubectl delete tenant customer-acme
kubectl delete namespace tenant-acme   # deletes everything in it
```

## CloudFoundry Isolation

On CF, isolation is driven by the operator's `CF_ISOLATION_TIER` and `CF_SHARED_ORG` environment variables, for all tenants alike. The `isolationTier` of a Tenant isn't used:

- `CF_ISOLATION_TIER=dedicated`: each tenant's agents run in a CF **org** named after the tenant, in a space `muto-agents`.
- `CF_ISOLATION_TIER=shared`: all tenants share one org (`CF_SHARED_ORG`), and each tenant's agents run in a **space** named after the tenant.

"Named after the tenant" means the `metadata.name` of the Tenant, which is also the job's `tenantRef`.

The adapter resolves (and caches) the org/space GUIDs via the CF API - it does not create orgs or spaces for you. Create them yourself before a tenant's first job runs:

```bash
# dedicated tier
cf create-org customer-acme
cf create-space muto-agents -o customer-acme

# shared tier
cf create-space customer-acme -o acme-shared-org
```

Roles, quotas and security groups of these orgs and spaces are up to you as well.

## Message Bus Topic Isolation

Muto doesn't separate tenants on a message bus. The operator passes `messageBus.topic` of a job to its agents unchanged: it adds no tenant prefix and doesn't check the name, so a job can name another tenant's topic. Starting topics with `tenant.<tenant>.` is a convention.

`core/tenant` has Go functions for the convention, `TopicPrefix(tenantID)` and `ValidateTopic(tenantID, topic)`. No part of Muto calls `ValidateTopic` to reject a topic, and the NATS and Kafka packages don't either.

To enforce the separation, configure your bus:

- **NATS with JetStream**: Give each tenant its own [NATS account](https://docs.nats.io/running-a-nats-service/configuration/securing_nats/accounts) with JetStream enabled, or its own server. Streams and subjects of one account aren't visible in another. Subject permissions alone don't isolate JetStream tenants within one account: clients also need access to `$JS.API.>` and `_INBOX.>`. With only `tenant.<tenant>.>`, publishing and subscribing fail; with the other two added, a tenant can create a consumer on another tenant's stream and read its messages.
- **Kafka**: Give each tenant its own user, with prefixed ACLs on topics that start with `tenant.<tenant>.`. Include the final dot, so that the ACL for `tenant.a.` doesn't also match the topics of a tenant `ab`.

## What You Still Have to Set Up Yourself

None of the following are created by Muto. These are plain Kubernetes objects you apply against the namespace a `Tenant` creates, if you want them.

They apply to agents of `AgentJob`s. Agents started through the [MCP server](../api-reference/mcp-tools.md#limitations) run in the server's own namespace (`MUTO_NAMESPACE`), whatever their tenant.

**Resource quotas:**

```yaml
apiVersion: v1
kind: ResourceQuota
metadata:
  name: tenant-acme-quota
  namespace: tenant-acme
spec:
  hard:
    requests.cpu: "50"
    requests.memory: 100Gi
    pods: "500"
---
# Muto sets no requests on agent Pods, and with this quota Kubernetes
# rejects Pods without them, so set defaults
apiVersion: v1
kind: LimitRange
metadata:
  name: agent-defaults
  namespace: tenant-acme
spec:
  limits:
    - type: Container
      defaultRequest:
        cpu: 500m
        memory: 512Mi
      default:
        cpu: "2"
        memory: 512Mi
```

**Network policy:**

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: deny-cross-tenant
  namespace: tenant-acme
spec:
  podSelector: {}
  policyTypes: [Ingress]
  ingress:
  - from:
    - podSelector: {}
```

This lets only Pods of the same namespace connect to the tenant's Pods. The operator doesn't connect to agents, so it needs no exception. The policy has no effect if your cluster's network plugin doesn't support network policies, and it doesn't limit outgoing connections, for example to a shared database.

**Per-tenant RBAC:**

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: tenant-viewer
  namespace: tenant-acme
rules:
- apiGroups: ["muto.io"]
  resources: ["agentjobs"]
  verbs: ["get", "list", "watch"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: tenant-viewer
  namespace: tenant-acme
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: tenant-viewer
subjects:
- apiGroup: rbac.authorization.k8s.io
  kind: Group
  name: acme-users        # a group from your cluster's authentication
```

Whoever may `create` `agentjobs` in a namespace can run any image there, as the namespace's `default` ServiceAccount, even without permission to create Pods. Don't give that ServiceAccount more permissions than all those users should have.

(For the RBAC the **operator itself** needs cluster-wide to manage all tenants, see [Security Configuration](./tls-security.md#kubernetes-rbac) - that's the chart-managed `ClusterRole`, a separate thing from the per-tenant `Role` above.)

## See Also

- [CRD Types](../api-reference/crd-types.md#tenant) - every field of `Tenant`
- [Environment Variables](./environment-variables.md) - `CF_ISOLATION_TIER`, `CF_SHARED_ORG`, and other configuration variables
- [Security Configuration](./tls-security.md) - what RBAC/TLS Muto itself manages vs. what's on you
- [Message Bus Setup](./message-bus-setup.md) - running a message bus for your agents
