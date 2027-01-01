# Kubernetes Platform Architecture

Muto runs as an operator in the cluster, using Kubernetes CRDs (Custom Resource Definitions) to declare and manage agent workloads. This section describes how Muto integrates with Kubernetes.

## Deployment Model

The Helm chart installs the operator as one Deployment. The examples use the release name `muto-operator` and the namespace `muto-system`:

```
┌─────────────────────────────────────────────────────────┐
│           Namespace muto-system                         │
│                                                         │
│  ┌───────────────────────┐      ┌────────────────────┐  │
│  │ muto-operator         │◄─────┤ Kubernetes API     │  │
│  │ (Deployment)          │      │ (stores Muto's     │  │
│  │ ├─ Reconcilers        │      │  resources)        │  │
│  │ └─ Platform adapter   │      └────────────────────┘  │
│  └────────┬──────────────┘                              │
└───────────┼─────────────────────────────────────────────┘
            │
            │ Creates namespaces, creates and deletes Pods
            ▼
┌─────────────────────────────────────────────────────────┐
│         Tenant Namespaces                               │
│                                                         │
│  agents-tenant-a/                 agents-tenant-b/      │
│  ├─ AgentJobs                     ├─ AgentJobs          │
│  ├─ AgentFleets                   ├─ AgentFleets        │
│  └─ Pods (agents)                 └─ Pods (agents)      │
└─────────────────────────────────────────────────────────┘
```

The chart turns on leader election, so with several replicas one reconciles and the others stand by. The MCP server isn't part of the chart; an MCP client starts it.

## Custom Resource Definitions (CRDs)

Muto defines three CRDs, all in `muto.io/v1alpha1`. The [CRD reference](../api-reference/crd-types.md) describes every field.

### Tenant

Names a tenant and the namespace its jobs run in. It is cluster-scoped.

```yaml
apiVersion: muto.io/v1alpha1
kind: Tenant
metadata:
  name: acme-corp
spec:
  namespace: agents-acme-corp
  isolationTier: shared
  messageBus:
    type: nats
```

The operator creates the namespace, and nothing else. `isolationTier` and the types `nats` and `kafka` are accepted but not acted on. A Tenant has no settings for quotas, RBAC or network policies.

### AgentJob

Runs one or more agents to completion.

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: data-pipeline
  namespace: agents-acme-corp   # the Tenant's spec.namespace
spec:
  tenantRef: acme-corp
  trigger:
    type: manual
  agents:
    - role: extractor
      image: acme/extractor:v1
  ttlAfterCompletion: 3600
```

A job starts as soon as it is created, once. `trigger.type` also accepts `cron` and `event`, but they are not acted on. There are no fields for resources, retries or timeouts.

### AgentFleet

Lists jobs by name and counts how many exist, are running, and have finished. It doesn't start, order or cancel jobs, and it recounts only when the fleet itself changes.

## Controller Architecture

The operator follows Kubernetes control loop patterns:

```
┌─────────────────────────────────────┐
│   Kubernetes API Server             │
│   (Tenants, AgentJobs, AgentFleets) │
└──────────────────┬──────────────────┘
                   │
                   │ watch events
                   ▼
┌─────────────────────────────────────┐
│   Workqueue                         │
│   (pending reconciliation items)    │
└──────────────────┬──────────────────┘
                   │
                   │ dequeue
                   ▼
┌─────────────────────────────────────┐
│   Reconciler                        │
│   (drive current → desired state)   │
└──────────────────┬──────────────────┘
                   │
                   │ create/delete
                   ▼
┌─────────────────────────────────────┐
│   Kubernetes Resources              │
│   (Namespaces, Pods)                │
└─────────────────────────────────────┘
```

**Reconciliation flow:**
1. The operator watches its three kinds of resources for changes
2. Changes are enqueued to a workqueue per kind
3. The reconciler takes an item from the queue
4. It compares the resource with what exists, and creates or deletes what is needed
5. It updates the resource's status
6. It requeues the item after an error, or after 5 seconds while a job is running

The operator doesn't watch Pods. It checks the Pods of running jobs at that interval.

## Job Execution on Kubernetes

When a Tenant is created, the operator creates its namespace, if it doesn't exist.

When an AgentJob is created in that namespace, the operator:

1. **Checks** that the Tenant exists and has this namespace
2. **Creates a Pod for each agent**, with one container that runs your image with its own entrypoint, and the [injected variables](../configuration/environment-variables.md#injected-into-agent-containers). Only the image `busybox:latest` gets a command from Muto, which sleeps for 30 seconds
3. **Checks the Pods** every 5 seconds and records each agent's result
4. **Sets the phase** to `Succeeded` or `Failed` when all have finished
5. **Deletes the job and its Pods** after `ttlAfterCompletion` seconds, if that is set

The Pods have no resource requests or limits and mount no ConfigMaps or Secrets. They run as the namespace's `default` ServiceAccount, without its token.

## Scaling Model

- **More agents**: `maxReplicas` is the number of agents started for a role. All are started at once, and nothing scales them while the job runs. Muto creates no `HorizontalPodAutoscaler`
- **Resources per agent**: Set defaults with a `LimitRange` in the tenant's namespace
- **Limits per tenant**: Set a `ResourceQuota` in the tenant's namespace. See [Job Sizing and Resource Allocation](../usage/best-practices.md#job-sizing-and-resource-allocation)
- **Cluster size**: A cluster autoscaler reacts to agent Pods as to any others. It needs Pods with resource requests, so set the `LimitRange` first. Jobs can't set node selectors or affinities

## Multi-Tenancy on Kubernetes

Muto gives each tenant a namespace, and starts no agents for a job outside the namespace of its Tenant. It does **not** enforce anything else: without further setup, Pods of different tenants can reach each other over the network, and one tenant can use up the cluster's resources.

You add the rest with standard Kubernetes objects in each tenant's namespace:

- **RBAC**, so that a tenant's users can work only in their own namespace
- **`NetworkPolicy`**, so that other tenants' Pods can't connect
- **`ResourceQuota` and `LimitRange`**, to limit resource use

[Multi-Tenant Setup](../configuration/multi-tenant-setup.md#what-you-still-have-to-set-up-yourself) has examples for each. Agents started through the [MCP server](../api-reference/mcp-tools.md#limitations) don't run in their tenant's namespace, so these objects don't apply to them.

## Observability

### Status Tracking

The AgentJob status has the phase and the result of each agent:

```yaml
status:
  phase: Running
  activeAgents: 2
  startedAt: "2026-09-05T10:30:00Z"
  agentIDs:
    - agents-acme-corp/data-pipeline-extractor
    - agents-acme-corp/data-pipeline-loader
  agentKeys:
    - extractor/0
    - loader/0
  agentResults:
    agents-acme-corp/data-pipeline-extractor: Succeeded
```

There are no status conditions.

### Events

The operator emits no Kubernetes events for its resources. The agents' Pods have the usual ones, such as `Scheduled`, `Pulled` and `Started`:

```bash
kubectl describe pods -n agents-acme-corp -l muto.io/job=data-pipeline
```

### Metrics
The operator exports controller-runtime's built-in Prometheus metrics on `:8080/metrics`, such as `controller_runtime_reconcile_total`, `controller_runtime_reconcile_time_seconds` and `workqueue_depth`, labelled by `controller` (`tenant`, `agentjob`, `agentfleet`), alongside the job- and tenant-level `muto_*` metrics. See [Monitoring and Observability](../operations/monitoring-observability.md).

## Advantages of Kubernetes Platform

✅ **Native integration** with existing Kubernetes infrastructure  
✅ **Standard tooling** (kubectl, Helm, kustomize) for operations  
✅ **Rich ecosystem** (monitoring, networking, storage solutions)  
✅ **RBAC, quotas and network policies** that you can add to each tenant's namespace  
✅ **Standby replicas** of the operator, via leader election  

## Related Documentation

- [:octicons-book-24: **Platform Design**](./platform-design.md) - Adapter abstraction
- [:octicons-book-24: **Architecture Overview**](./overview.md) - System architecture
- [:octicons-book-24: **Deployment**](../deployment/kubernetes/install.md) - K8s installation guide
