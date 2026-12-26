# Reconcilers: Control Loops and Reconciliation Pattern

Reconcilers are the core pattern in Muto. They continuously watch for desired state and make reality match it. This document explains how reconcilers work and describes the built-in reconcilers.

## The Reconciliation Pattern

Reconciliation is a control loop that implements the Kubernetes operator pattern:

```
┌──────────────────────────────────────────────────────┐
│ Reconciliation Loop (runs continuously)              │
└──────────────────────────────────────────────────────┘

WATCH Phase
  │
  ├─ Watch for changes to resources (Tenant, AgentJob, AgentFleet)
  ├─ When one changes, add it to the work queue
  │
  ▼

DEQUEUE Phase
  │
  ├─ Get next resource from work queue
  │
  ▼

RECONCILE Phase
  │
  ├─ Load resource spec (desired state)
  ├─ Load current status (actual state)
  ├─ Compare desired vs actual
  ├─ If drift detected:
  │   - Take corrective actions
  │   - Create/delete platform resources
  │   - Update resource status
  ├─ If no drift:
  │   - Do nothing (idempotent)
  │
  ▼

QUEUE RESULT Phase
  │
  ├─ If successful:
  │   - Done, or look again later (running jobs, TTL)
  ├─ If failed:
  │   - Requeue with exponential backoff
  │
  └─ Goto WATCH Phase
```

## Reconciler Interface

All reconcilers implement a standard interface with two main methods:

- **Reconcile()** - Called when a resource needs reconciliation. Takes the resource identifier and returns a result indicating success/failure and retry behavior.
- **SetupWithManager()** - Registers the reconciler with the control manager so it watches the appropriate resources.

### Reconciliation Pattern in Practice

A typical reconciliation flow:

1. **Load desired state** - Fetch the job/tenant/resource definition
2. **Load actual state** - Get the current status from the platform
3. **Compare** - Check if actual matches desired
4. **Act** - If drift detected, take corrective actions (create/delete resources)
5. **Update status** - Record the new state in the resource
6. **Return result** - Indicate success or schedule retry if needed

## Key Properties of Reconcilers

### Idempotent

Running reconciliation twice with the same inputs produces the same result. If reconciliation of a job was interrupted while it created Pods, the next attempt finds the existing Pods and creates only the missing ones.

### Resilient to Transient Failures

If reconciliation fails, it's automatically retried with exponential backoff. For example, if the API server is temporarily unavailable, creating a Pod fails and the reconciler returns the error. On a later attempt, the API server is back and the creation succeeds.

This covers the operator's own work only. An agent that fails isn't started again.

### Observable

Reconcilers log as JSON by default. Each line carries controller-runtime's context (`controller`, `namespace`, `name`, `reconcileID`), for example (shortened):

```json
{"level":"info","ts":"2026-09-12T09:46:39Z","msg":"adding tenant finalizer","controller":"tenant","controllerKind":"Tenant","name":"demo-tenant","reconcileID":"c0c3b48e-78e4-42f5-86ae-334acbd8aa8f","tenant":"demo-tenant","finalizer":"muto.io/tenant-cleanup"}
```

Reconcile counts, errors and durations are exported as `controller_runtime_reconcile_*` metrics; see [Monitoring and Observability](../operations/monitoring-observability.md).

## Built-in Reconcilers

The operator has three reconcilers. Each watches only its own kind of resource. For reference details, see [Reconcilers Reference](../api/reconcilers.md).

### 1. TenantReconciler

Ensures that the tenant's namespace exists.

**Watches:** Tenant resources

**Reconciliation logic:**
1. Add the finalizer `muto.io/tenant-cleanup`
2. Create the namespace in `spec.namespace`, if it doesn't exist
3. Set `status.ready`

**Example:**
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

The reconciler creates the namespace `tenant-a` with the label `muto.io/tenant: tenant-a`. It creates no RBAC, quotas or network policies, and no CloudFoundry orgs or spaces; [set those up yourself](../configuration/multi-tenant-setup.md#what-you-still-have-to-set-up-yourself).

It also has code for a per-tenant A2A gateway and its cleanup. Neither works at present, which is why [a deleted Tenant needs its finalizer removed by hand](../api-reference/crd-types.md#deletion).

### 2. AgentJobReconciler

Starts the agents of a job on the operator's platform and follows them until they have finished.

**Watches:** AgentJob resources

**Reconciliation logic**, by `status.phase`:

- **No phase or `Pending`**: Check the Tenant and the namespace, then start each agent through the platform adapter
- **`Running`**: Ask the adapter for each agent's result, every 5 seconds, until all have finished
- **`Succeeded` or `Failed`**: Wait for `ttlAfterCompletion`, if it is set
- **`Terminating`**: Delete the agents and the job

When a job is deleted, the finalizer `muto.io/agentjob-cleanup` makes the reconciler delete its agents first. [Agent Lifecycle](./agent-lifecycle.md) describes the transitions in detail.

`spec.trigger` isn't evaluated: `cron` and `event` are accepted, but every job starts right away.

### 3. AgentFleetReconciler

Counts the jobs of a fleet.

**Watches:** AgentFleet resources

**Reconciliation logic:**
1. Get each job in `spec.jobRefs`
2. Write the number of existing, running and finished jobs to the status

It runs when the fleet changes, not when one of its jobs does, so the counts can be out of date.

### Not a Reconciler: EventWatcher

`platform/k8s/eventwatcher.go` has an `EventWatcher` type that subscribes to a message bus topic. Neither the operator nor the MCP server uses it: Muto reacts to no messages, and it learns about finished Pods and tasks by polling.

## Custom Reconcilers

The operator can't load further reconcilers, and there is no setting to turn the built-in ones on or off. For domain-specific logic, write your own controller that runs beside the operator and watches Muto's resources or your own. See [Building Custom Reconcilers](../usage/examples/custom-reconciler.md).

## Reconciliation Queues

Each reconciler has its own work queue, with one worker:

```
AgentJob created, changed or deleted
5 seconds passed for a running job
Retry after an error
         │
         ▼
┌──────────────────────┐
│ Work Queue: agentjob │
│ ├─ tenant-a/job-1    │
│ ├─ tenant-a/job-2    │
│ ├─ tenant-b/job-3    │
│ └─ ...               │
└──────────┬───────────┘
           ▼
     ┌───────────┐
     │ 1 worker  │  (Reconciles one job at a time)
     └───────────┘
```

Reconciling a job doesn't wait for its agents, so one worker can follow many running jobs. The number of workers and the backoff can't be configured; see [Reconciler Configuration](../configuration/reconciler-config.md).

## Reconciliation Guarantees

### At-Least-Once Processing
Every change to a resource is processed at least once, although several quick changes may be processed together. If a reconciliation fails, it is retried, with growing pauses:

```
New AgentJob created
    │
    ├─ Reconciliation attempt 1: Network error
    │   → Retry after a short pause
    │
    ├─ Reconciliation attempt 2: API timeout
    │   → Retry after a longer pause
    │
    └─ Reconciliation attempt 3: Success
       Agents started
```

### No Duplicate Agents
Repeated attempts to start a job don't start an agent twice:

```
Job in phase Pending
    │
    ├─ Reconciliation 1: Creates Pod A; creating Pod B fails
    ├─ Reconciliation 2: Pod A exists → kept. Creates Pod B
    └─ Phase Running: no more Pods are created
```

### Eventual Consistency
After transient failures of the platform, a job still reaches `Running`, and a deleted job's agents are still removed. The outcome of the agents is not retried: a job in phase `Failed` stays there.

---

## Next Steps

- **[Agent Lifecycle](./agent-lifecycle.md)** - State transitions that reconcilers drive
- **[Platform Design](./platform-design.md)** - Adapters called by reconcilers
- **[Concepts (Control Loop)](../getting-started/concepts.md#control-loop)** - Return to concepts
