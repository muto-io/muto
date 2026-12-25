# Core Concepts

Understand the fundamental concepts that make up Muto.

## Agent

An **Agent** is a containerized workload that runs independently until it is done, and can coordinate with other agents.

- **Runs to completion**: An agent is finished when its container exits; exit code 0 means success
- **Containerized**: Runs as a Pod on Kubernetes, or as a task on CloudFoundry
- **Identity**: Each agent has a role, which it receives in `MUTO_ROLE`
- **Self-contained**: On Kubernetes, the image defines what the agent does; a job can't pass arguments or environment variables
- **Scalable**: Multiple agents of a role can run in parallel

**Example:** A data processing agent that reads input data from object storage and writes its results back.

## Agent Job

An **Agent Job** (or simply "Job") is a request to run one or more agents. It is an `AgentJob` resource.

- **Declarative**: Define which agents to run, Muto starts and tracks them
- **Runs once**: A job starts as soon as it is created, and all its agents start together. To run it again, create a new one
- **Traceable**: On Kubernetes, the job's name is in the `muto.io/job` label of its Pods and in the agents' `MUTO_JOB_ID`; on CloudFoundry, it is in the names of its tasks
- **Monitorable**: The status has the phase of the job and the result of each agent; logs are in the Pods
- **Cleaned up**: `ttlAfterCompletion` deletes the job and its Pods some time after it has finished

Jobs have no timeouts, retries, priorities or schedules. [Scheduling Agent Jobs](../usage/scheduling-agent-jobs.md#what-a-job-cant-set) says what to do instead.

**Example:** "Run three workers and one reporter, and tell me when all have finished."

## Job States

Every agent job follows a state machine:

```
Pending ──► Running ──► Succeeded ──┐
               │                    ├─(TTL passed)─► Terminating ──► deleted
               └──────► Failed ─────┘
```

- **Pending**: The operator is creating the agents
- **Running**: All agents have been created
- **Succeeded**: Every agent exited with code 0
- **Failed**: Every agent finished, and at least one failed. Failed jobs aren't retried
- **Terminating**: `ttlAfterCompletion` has passed, the agents are being deleted

A job without a phase hasn't been accepted by the operator, for example because its Tenant doesn't exist. To cancel a job, delete it.

## Tenant

A **Tenant** groups the jobs of one team or customer. Each tenant has:

- **Its own place for agents**: A namespace on Kubernetes, which the operator creates; an org or space on CloudFoundry, which you create
- **Its own jobs**: An `AgentJob` must be in the namespace of its Tenant, or no agents are started
- **Its own metrics**: Muto's job metrics have a `tenant` label

The namespace alone doesn't isolate tenants from each other. RBAC, quotas, network policies and access to the message bus are up to you, see [Multi-Tenant Setup](../configuration/multi-tenant-setup.md#what-you-still-have-to-set-up-yourself).

**Example:** In a SaaS platform, each customer is a tenant.

## Platform

A **Platform** is the underlying execution environment.

- **Kubernetes**: Agents are Pods
- **CloudFoundry**: Agents are tasks
- **Adapter pattern**: The reconciler for jobs is platform-agnostic; adapters implement platform-specific details

An operator uses one platform, chosen with [`MUTO_PLATFORM`](../configuration/environment-variables.md#muto_platform). Tenants and jobs are Kubernetes resources on both, so CloudFoundry needs a Kubernetes API too.

## Reconciler

A **Reconciler** is a control loop that watches for desired state and makes reality match it.

- **Watch**: Monitor Muto's resources for changes
- **Detect Drift**: Compare desired vs. actual state
- **Reconcile**: Take actions to reach desired state
- **Retry**: Handle transient failures with backoff

**Built-in Reconcilers:**
- **TenantReconciler**: Creates tenant namespaces
- **AgentJobReconciler**: Starts, checks and deletes the agents of a job
- **AgentFleetReconciler**: Counts the state of a list of jobs

**Extensibility**: You can write [your own controllers](../usage/examples/custom-reconciler.md) for domain-specific logic.

## Message Bus

A **Message Bus** enables asynchronous communication between agents. You run it yourself, for example NATS or Kafka, and your agents connect to it. Muto doesn't deploy a bus, connect to one or send messages.

- **What Muto does**: On Kubernetes, it passes `spec.messageBus.topic` of the job to all its agents as `MUTO_MESSAGEBUS_TOPIC`
- **What your agents do**: Connect to the bus, publish and subscribe. Build the address into the image, and let agents read credentials at run time
- **Topic names**: Start topics with `tenant.<tenant>.` (e.g., `tenant.tenant-a.data-pipeline`) to keep tenants apart. This is a convention; nothing enforces it

**Use Cases:**
- Agent A publishes a result; Agent B subscribes and processes it
- Several agents share a queue of work

**Example Message**, in a format that your agents agree on:
```json
{
  "jobId": "data-pipeline",
  "status": "extracted",
  "outputPath": "s3://my-bucket/data-pipeline/extracted.json"
}
```

See [Message-Driven Coordination](../usage/multi-agent-patterns.md#pattern-5-message-driven-coordination) for a complete example.

## Control Loop

Muto's core pattern: continuous reconciliation.

```
┌─────────────────────────────────────────────┐
│ Watch Events (Muto resources change)        │
└──────────────────┬──────────────────────────┘
                   ▼
┌─────────────────────────────────────────────┐
│ Detect Drift (compare desired vs. actual)   │
└──────────────────┬──────────────────────────┘
                   ▼
┌─────────────────────────────────────────────┐
│ Reconcile (take corrective actions)         │
└──────────────────┬──────────────────────────┘
                   ▼
┌─────────────────────────────────────────────┐
│ Record the result in the resource's status  │
└──────────────────┬──────────────────────────┘
                   ▼
            ┌──────────────┐
            │ Loop back    │
            │ to Watch     │
            └──────────────┘
```

This pattern ensures:
- **Resilience**: If a step fails, the next loop iteration will retry
- **Eventual consistency**: System converges to desired state even after failures
- **Observable**: Reconciliations are counted and timed in the operator's metrics, and errors are logged

While a job is `Running`, the operator checks its agents every 5 seconds.

## Declarative vs. Imperative

Muto uses **declarative** configuration: you describe which agents to run, and Muto starts and tracks them.

**Declarative (Muto way):**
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
---
# Create this once the operator has created the namespace
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: market-scan
  namespace: tenant-a
spec:
  tenantRef: tenant-a
  trigger:
    type: manual
  agents:
    - role: news-scanner
      image: registry.example.com/news-scanner:v1.0.0
    - role: price-scanner
      image: registry.example.com/price-scanner:v1.0.0
      maxReplicas: 2
  ttlAfterCompletion: 3600
```

You declare "run one news scanner and two price scanners"; Muto starts them, records their results, and deletes them an hour after they have finished.

**Imperative (traditional way):**
```bash
# Start each agent
kubectl run news-scanner --image=registry.example.com/news-scanner:v1.0.0 --restart=Never
kubectl run price-scanner-0 --image=registry.example.com/price-scanner:v1.0.0 --restart=Never
kubectl run price-scanner-1 --image=registry.example.com/price-scanner:v1.0.0 --restart=Never
# Check each one
kubectl get pods
# Clean up
kubectl delete pod news-scanner price-scanner-0 price-scanner-1
```

Agents that depend on each other's results belong in separate jobs, or have to wait for each other. See [Multi-Agent Patterns](../usage/multi-agent-patterns.md).

## Summary Diagram

```
User
   │
   ├─ Create Tenant and AgentJob (declarative)
   │
   ▼
Muto Operator (control loops)
   │
   ├─ Create the tenant's namespace
   ├─ Start the agents of the job
   ├─ Check them until all have finished
   ├─ Record the result in the job's status
   │
   ▼
Agents Execute
   │
   └─ Write results to storage, or exchange messages
      over a bus that you run
```

---

## Next Steps

- **[Quick Start](../getting-started/quick-start.md)** - See concepts in action
- **[Architecture Overview](../getting-started/architecture-overview.md)** - Deeper technical details
