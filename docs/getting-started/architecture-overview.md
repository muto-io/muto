# How Muto Works: Architecture Overview

Understand the high-level design of Muto.

## System Components

Muto consists of three main layers:

### 1. User/API Layer
- **kubectl/Helm**: Kubernetes tools for declarative management
- **Claude/LLM**: Interacts with the Muto MCP server via MCP protocol
- **Kubernetes API**: Stores the `Tenant`, `AgentJob` and `AgentFleet` resources

### 2. Muto Orchestration Layer
- **Operator** (`muto-operator`): Kubernetes-native controller that manages state
- **Reconcilers**: Control loops in the operator that ensure desired state
- **MCP server** (`muto-mcp`): Starts agents for MCP clients, with a scheduler that keeps its jobs in memory

### 3. Execution Layer
- **Kubernetes Platform**: Each agent is a Pod
- **CloudFoundry Platform**: Each agent is a task

A message bus isn't part of Muto. If your agents exchange messages, you run the bus yourself.

## Data Flow

### Scenario 1: User Schedules an Agent Job (Kubernetes)

```
1. User creates an AgentJob in the namespace of its Tenant
   kubectl create -f job.yaml

2. Kubernetes API server persists it in etcd

3. Muto operator watches AgentJobs
   New job → triggers reconciliation

4. AgentJobReconciler processes the job:
   - Checks that the Tenant exists and has this namespace
   - Updates job status to Pending
   - Creates a Pod for each agent
   - Updates job status: Pending → Running

5. Kubernetes scheduler assigns Pods to nodes
   kubelet pulls container images and starts the agents

6. The reconciler checks the Pods every 5 seconds

7. When all have finished, it updates the job status:
   Running → Succeeded (or Failed)

8. User looks at the results:
   kubectl get agentjob job-name -n tenant-a -o yaml
   kubectl logs -n tenant-a -l muto.io/job=job-name --prefix
```

### Scenario 2: Multi-Agent Workflow

All agents of a job start together, so stages that depend on each other are separate jobs. A script or program of yours submits them in order:

```
1. Script submits job "extract", and waits
   - The agent writes its result to object storage
   - Job status becomes Succeeded

2. Script submits job "transform", and waits
   - Several agents each read a part of the data,
     and write their results
   - Job status becomes Succeeded when all have finished

3. Script submits job "aggregate", and waits
   - The agent combines the results
```

[Example: Multi-Agent Data Pipeline](../usage/examples/multi-agent-workflow.md) is a complete version of this. Alternatively, the agents of one job can wait for each other's messages; see [Message-Driven Coordination](../usage/multi-agent-patterns.md#pattern-5-message-driven-coordination).

## Platform Abstraction

Muto abstracts away platform differences using the adapter pattern:

```
      Operator                     MCP server
   AgentJobReconciler               Scheduler
          │                             │
          └──────────────┬──────────────┘
                         │
             ┌───────────┴───────────┐
             │ PlatformAdapter       │
             │ ├─ SpawnAgent         │
             │ ├─ AgentStatus        │
             │ ├─ WatchAgent         │
             │ └─ TerminateAgent     │
             └───────────┬───────────┘
             ┌───────────┴───────────┐
             ▼                       ▼
        K8s Adapter             CF Adapter
             │                (operator only)
             ▼                       ▼
        Kubernetes              CloudFoundry
        (Pods)                  (Tasks)
```

The operator uses the adapter that [`MUTO_PLATFORM`](../configuration/environment-variables.md#muto_platform) names. With CloudFoundry, tenants and jobs are still Kubernetes resources.

## Reconciliation Loop (The Heart of Muto)

Reconciliation is a continuous control loop that ensures reality matches the desired state:

```
START
  │
  ▼
┌─────────────────────────────────────────────┐
│ WATCH: Wait for a reason to act             │
│ - AgentJob created, changed or deleted      │
│ - 5 seconds passed for a running job        │
│ - TTL of a finished job passed              │
└──────────────────┬──────────────────────────┘
                   │
                   ▼
┌─────────────────────────────────────────────┐
│ DETECT DRIFT: Compare desired vs. actual    │
│ - Agents that haven't been started yet?     │
│ - Agents that have finished?                │
└──────────────────┬──────────────────────────┘
                   │
                   ▼
┌─────────────────────────────────────────────┐
│ ACT: Take corrective actions                │
│ - Start missing agents                      │
│ - Delete agents of deleted or expired jobs  │
└──────────────────┬──────────────────────────┘
                   │
                   ▼
┌─────────────────────────────────────────────┐
│ RECORD: Update the job's status             │
│ - If a step failed, retry with backoff      │
└──────────────────┬──────────────────────────┘
                   │
                   ▼
                 START (loop)
```

**Key properties:**
- **Idempotent**: Running reconciliation twice is safe
- **Resilient**: Failed steps of the operator are retried. Agents that fail are not
- **Observable**: Each reconciliation is counted in the metrics, and errors are logged

## Multi-Tenancy Model

Each tenant has its own namespace, and its jobs must be in it:

```
Tenant A              Tenant B              Tenant C
│                     │                     │
├─ Namespace: a       ├─ Namespace: b       ├─ Namespace: c
└─ Jobs and Pods      └─ Jobs and Pods      └─ Jobs and Pods
```

On CloudFoundry, each tenant has its own org or space instead.

Muto creates no RBAC, quotas or network policies for a tenant; see [Multi-Tenant Setup](../configuration/multi-tenant-setup.md#what-you-still-have-to-set-up-yourself). On a message bus, start topics with `tenant.<tenant>.` to keep tenants apart. Only the access control of your bus can enforce that.

## Monitoring & Observability

The operator exposes the observability that controller-runtime provides:

```
Muto Operator
        │
        ├─ Logs (JSON by default, stdout)
        │  └─ e.g. "adding tenant finalizer", reconcile errors
        │
        ├─ Prometheus Metrics (:8080/metrics)
        │  ├─ controller_runtime_reconcile_total (counter)
        │  ├─ controller_runtime_reconcile_time_seconds (histogram)
        │  ├─ workqueue_depth (gauge)
        │  └─ muto_jobs_total, muto_job_duration_seconds, muto_agents_running, ... (custom)
        │
        └─ Health Probes (:8081/healthz, :8081/readyz)
```

OpenTelemetry tracing is available across the reconcile/scheduler/platform-adapter path.

## Extensibility

### Custom Reconcilers
Muto's resources are ordinary Kubernetes resources, so your own controller can watch and create them, for example to alert on long-running jobs or to submit failed ones again. It runs beside the operator; the operator itself has no plugin mechanism. See [Building Custom Reconcilers](../usage/examples/custom-reconciler.md).

### Admission Rules
Muto has no validation or mutation webhooks of its own. Kubernetes admission control works on its resources as on any other, for example a `ValidatingAdmissionPolicy` that only allows images from your registry.

### Message Bus
Your agents choose and connect to the message bus, so you can use any that your images support.

---

## Next Steps

- **[Quick Start](./quick-start.md)** - See it in action
- **[Architecture Deep Dives](../architecture/overview.md)** - Detailed component docs
- **[Deployment](../deployment/k8s.md)** - Run in production
