# CRD Type Reference

Muto defines three Kubernetes custom resources in the API group `muto.io`, version `v1alpha1`:

| Kind | Scope | Purpose |
|---|---|---|
| [`Tenant`](#tenant) | Cluster | Names a tenant and the namespace its jobs run in |
| [`AgentJob`](#agentjob) | Namespaced | Runs one or more agents to completion |
| [`AgentFleet`](#agentfleet) | Namespaced | Counts the state of a list of `AgentJob`s |

The schemas are generated from `platform/k8s/types/v1alpha1` into `deploy/crds/`. This page also says what the operator does with each field, because the schema accepts some fields that nothing acts on yet.

---

## Tenant

```yaml
apiVersion: muto.io/v1alpha1
kind: Tenant
metadata:
  name: tenant-a
spec:
  namespace: tenant-a
  isolationTier: shared
  messageBus:
    type: nats
```

### Spec

| Field | Type | Required | Meaning |
|---|---|---|---|
| `namespace` | string | yes | Namespace for this tenant's `AgentJob`s and agent Pods. The operator creates it if it doesn't exist, labeled `muto.io/tenant: <tenant name>`. |
| `isolationTier` | `shared` or `dedicated` | yes | Accepted but not acted on. On Cloud Foundry, isolation is set for the whole operator with [`CF_ISOLATION_TIER`](../configuration/environment-variables.md#cf_isolation_tier). |
| `messageBus` | object | set it always | See below. |
| `messageBus.type` | `nats`, `kafka` or `a2a` | yes, in `messageBus` | With `a2a`, agent Pods get the `MUTO_A2A_GATEWAY` and `MUTO_A2A_TOKEN` variables. `nats` and `kafka` are accepted but not acted on. |
| `messageBus.dedicated` | boolean | no, default `false` | With `type: a2a`, asks the operator for a gateway in the tenant's namespace, whatever the `isolationTier`. Ignored for `nats` and `kafka`. |

The schema doesn't require `messageBus`, but the operator can't process a Tenant without it: its first update would write an empty `messageBus.type`, which the schema rejects, so the Tenant never becomes ready.

Muto doesn't run a NATS or Kafka broker for a tenant, and doesn't create RBAC, quotas or network policies. See [Multi-Tenant Setup](../configuration/multi-tenant-setup.md#what-you-still-have-to-set-up-yourself).

#### A2A tenants

`messageBus.dedicated: true` with `type: a2a` doesn't work at present: the operator binary doesn't register the `Deployment` type, and the chart's `ClusterRole` grants no access to Secrets, Services or Deployments. Such a Tenant never becomes ready, and **it can block all other Tenants** until you change it and restart the operator. See [A2A gateway](../configuration/multi-tenant-setup.md#a2a-gateway) for the way out.

Without `dedicated`, you provide what the agent Pods refer to, in the tenant's namespace:

- a Service `a2a-gateway` on port 8080
- a Secret `muto-a2a-token` with the key `token`. Pods can't start without it.

### Status

| Field | Type | Meaning |
|---|---|---|
| `ready` | boolean | `true` once the namespace exists. |

### Deletion

The operator puts the finalizer `muto.io/tenant-cleanup` on each Tenant, to delete the A2A gateway with it. Because the operator binary doesn't register the `Deployment` type, that cleanup fails, and **a deleted Tenant stays in `Terminating`**. Remove the finalizer yourself:

```bash
kubectl delete tenant tenant-a --wait=false
kubectl patch tenant tenant-a --type merge -p '{"metadata":{"finalizers":null}}'
```

The namespace and everything in it stay. Delete the tenant's `AgentJob`s first, then the namespace, if you don't need them.

---

## AgentJob

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: data-pipeline
  namespace: tenant-a       # the Tenant's spec.namespace
spec:
  tenantRef: tenant-a
  trigger:
    type: manual
  agents:
    - role: extractor
      image: registry.example.com/extractor:v1.0.0
    - role: processor
      image: registry.example.com/processor:v1.0.0
      maxReplicas: 2
  messageBus:
    topic: tenant.tenant-a.data-pipeline
  ttlAfterCompletion: 3600
```

All agents of a job start together, as soon as the operator sees the job. There is no ordering between roles.

### Spec

| Field | Type | Required | Meaning |
|---|---|---|---|
| `tenantRef` | string | yes | Name of the Tenant. The job must be in that Tenant's `spec.namespace`; the API server accepts it elsewhere, but no agents are started. |
| `trigger.type` | `event`, `cron` or `manual` | yes | Accepted but not acted on: every job starts right away, once. Use `manual`. |
| `trigger.source` | string | no | Accepted but not acted on. |
| `agents` | list, at least 1 | yes | The agents to start. |
| `agents[].role` | string | yes | Name of the role. Used in the Pod name, as the container name and in the `muto.io/role` label. |
| `agents[].image` | string | on Kubernetes | Container image. Its own entrypoint runs, except for exactly `busybox:latest`, which Muto makes sleep for 30 seconds. On Cloud Foundry it is pushed as a Docker app, unless a staged app `muto-<tenant>-<role>` exists (see [deploy/cf](https://github.com/muto-io/muto/blob/main/deploy/cf/README.md#agent-runner-apps)). |
| `agents[].command` | string | on Cloud Foundry | Command of the Cloud Foundry task. Ignored on Kubernetes. |
| `agents[].maxReplicas` | integer, at least 1 | no, default 1 | Number of agents to start for this entry. All of them are started; nothing scales them. |
| `messageBus.topic` | string | no | Passed unchanged to agent Pods as `MUTO_MESSAGEBUS_TOPIC`. No tenant prefix is added, and there is no default. Not passed on Cloud Foundry. |
| `ttlAfterCompletion` | integer, at least 0 | no, default 0 | Seconds after completion until the job and its agents are deleted. `0` keeps them. |

There are no fields for a timeout, retries, dependencies, or a Pod's arguments, environment or resources.

**Agent names**: an agent is named `<job>-<role>`, or `<job>-<role>-<index>` when the job has several agents with that role, whether from `maxReplicas` or from listing the role in more than one `agents` entry. This is the Pod name on Kubernetes, and part of the task name on Cloud Foundry. Avoid a role that matches another role plus an index (`worker-1` beside a repeated `worker`): both agents get the same name.

On Kubernetes the job name and tenant name become label values, so keep each to 63 characters. A role must be a valid container name: lowercase letters, digits and hyphens, at most 63 characters. The API server doesn't check this on the `AgentJob`; the Pod can't be created and the job stays `Pending`.

### Status

| Field | Type | Meaning |
|---|---|---|
| `phase` | string | See below. |
| `activeAgents` | integer | Number of agents started. Removed from the status when the job finishes, not reduced as each agent finishes. |
| `startedAt` | timestamp | When all agents had been created and the job became `Running`. |
| `completedAt` | timestamp | When the job became `Succeeded` or `Failed`. |
| `agentIDs` | list of strings | ID of each agent: `<namespace>/<pod>` on Kubernetes, the task GUID on Cloud Foundry. |
| `agentKeys` | list of strings | `<role>/<index>` of each entry in `agentIDs`, in the same order. |
| `agentResults` | map | `Succeeded` or `Failed` for each finished agent ID. |

| Phase | Meaning |
|---|---|
| empty | The operator hasn't accepted the job. It stays like this while the Tenant doesn't exist or has another namespace. |
| `Pending` | Agents are being created. |
| `Running` | All agents were created. A Pod may still be waiting, for example for its image. |
| `Succeeded` | Every agent finished successfully. |
| `Failed` | Every agent finished and at least one failed. A Pod deleted before its result was recorded counts as failed. |
| `Terminating` | `ttlAfterCompletion` has passed and the agents are being deleted. A job you delete yourself keeps its phase. |

The operator checks running agents every 5 seconds. Failed agents aren't restarted, and a job has no maximum run time.

Errors aren't recorded in the status, and the operator emits no events for them. Look in its log:

```bash
kubectl logs -n muto-system deployment/muto-operator
```

### Deletion

The finalizer `muto.io/agentjob-cleanup` makes the operator delete a job's agents before the job disappears. This needs a running operator.

---

## AgentFleet

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentFleet
metadata:
  name: nightly
  namespace: tenant-a       # the namespace of the jobs
spec:
  tenantRef: tenant-a
  jobRefs:
    - data-pipeline
    - cleanup
```

A fleet only counts. It doesn't start, cancel or delete jobs, and deleting it leaves them alone.

### Spec

| Field | Type | Required | Meaning |
|---|---|---|---|
| `tenantRef` | string | yes | Accepted but not acted on. |
| `jobRefs` | list of strings | no | Names of `AgentJob`s in the fleet's own namespace. |

### Status

| Field | Type | Meaning |
|---|---|---|
| `totalJobs` | integer | Jobs in `jobRefs` that exist. |
| `runningJobs` | integer | Those in phase `Running`. |
| `completedJobs` | integer | Those in phase `Succeeded` or `Failed`. |

A count of 0 is left out of the status. The operator recounts when the fleet itself changes, not when one of its jobs does, so the counts can be out of date. For the current state, list the jobs:

```bash
kubectl get agentjobs -n tenant-a
```

---

## Working with the Resources

`kubectl explain` shows the fields and types that your cluster accepts. Some of its descriptions are out of date: they promise a message bus of its own for the `dedicated` tier, RBAC for each Tenant, tenant-prefixed topics and `cron`/`event` triggers, none of which exists. Go by this page for what a field does.

```bash
# The schema your cluster has
kubectl explain agentjob.spec.agents
kubectl explain tenant.spec.messageBus

# Keep a job for an hour after it completes
kubectl patch agentjob data-pipeline -n tenant-a --type merge -p '{"spec":{"ttlAfterCompletion":3600}}'

# Status only
kubectl get agentjob data-pipeline -n tenant-a -o jsonpath='{.status}'
```

All three kinds have a `status` subresource, which the operator writes. Changing `agents` after the job is `Running` has no effect; create a new job instead.

`v1alpha1` is the only version, and may change incompatibly.

---

## Related Documentation

- [Scheduling Agent Jobs](../usage/scheduling-agent-jobs.md)
- [Multi-Tenant Setup](../configuration/multi-tenant-setup.md)
- [Reconciler Behavior](../configuration/reconciler-config.md)
- [Environment Variables](../configuration/environment-variables.md#injected-into-agent-containers) - what agents receive
- [OpenAPI schemas](../api/openapi.yaml)
