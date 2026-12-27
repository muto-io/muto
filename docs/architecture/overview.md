# Architecture Overview

Muto is a multi-platform agent orchestration system that manages the lifecycle of distributed agent jobs across Kubernetes and CloudFoundry. This section describes the core architectural components and how they interact.

## System Architecture

```
┌───────────────────────────┐          ┌───────────────────────────┐
│ Kubernetes API            │          │ MCP client                │
│ (Tenants, AgentJobs,      │          │ (Claude, ...)             │
│  AgentFleets)             │          └─────────────┬─────────────┘
└─────────────┬─────────────┘                        │ stdio
              │ watch                                ▼
              ▼                        ┌───────────────────────────┐
┌───────────────────────────┐          │ muto-mcp                  │
│ muto-operator             │          │ └─ Scheduler (in memory)  │
│ └─ Reconcilers            │          └─────────────┬─────────────┘
└─────────────┬─────────────┘                        │
              │                                      │
              ▼                                      ▼
┌──────────────────────────────────────────────────────────────────┐
│ Platform adapters                                                │
│ ├─ Kubernetes                                                    │
│ └─ CloudFoundry (operator only)                                  │
└─────────────────────────────┬────────────────────────────────────┘
                              ▼
┌──────────────────────────────────────────────────────────────────┐
│ Agents: Pods on Kubernetes, tasks on CloudFoundry                │
└─────────────────────────────┬────────────────────────────────────┘
                              ▼
          Optional: a message bus or storage that you run
```

The operator and the MCP server are separate programs that don't share jobs.

## Core Components

### 1. Reconcilers
Control loops in the operator that drive actual state toward the desired state:
- **TenantReconciler**: Creates the tenant's namespace
- **AgentJobReconciler**: Handles job lifecycle (starting agents, checking them, cleaning up)
- **AgentFleetReconciler**: Counts the state of a list of jobs

There is no `EventWatcherReconciler`. `platform/k8s/eventwatcher.go` exists as a message-bus topic subscriber, but it's never instantiated by `muto-operator` or `muto-mcp` today.

See [:octicons-book-24: **Reconcilers**](./reconcilers.md) for detailed reconciliation patterns.

### 2. Platform Adapters
Abstract platform-specific details behind a unified interface:
- **Kubernetes Adapter**: Runs each agent as a Pod
- **CloudFoundry Adapter**: Runs each agent as a task on a runner app
- Each adapter implements the PlatformAdapter interface

The operator uses the one adapter that [`MUTO_PLATFORM`](../configuration/environment-variables.md#muto_platform) names, for all jobs. Muto doesn't choose a platform per job.

### 3. Scheduler
Starts and tracks the jobs of the MCP server, in memory. The operator doesn't use it. Placing Pods on nodes is left to Kubernetes, and placing tasks on cells to CloudFoundry.

### Message Bus
Not a component of Muto. If agents exchange messages, you run the bus, and your agents connect to it. On Kubernetes, the operator passes each agent the topic from its job.

See [:octicons-book-24: **Messaging Architecture**](./messaging.md) for details.

## Key Architectural Principles

### Platform Agnosticism
The job reconciler and the scheduler are independent of the underlying platform. Platform-specific concerns are isolated in adapter implementations. Muto's resources are stored in a Kubernetes API in both cases.

### Multi-Tenancy
- Each tenant has its own namespace on Kubernetes, and its own space or org on CloudFoundry
- An AgentJob must be in the namespace of its Tenant, or no agents are started
- Job metrics have a `tenant` label
- Muto sets up no RBAC, network policies, quotas or message bus permissions. Without them, tenants are **not** protected from each other; see [Multi-Tenant Setup](../configuration/multi-tenant-setup.md#what-you-still-have-to-set-up-yourself)

### Independent Agents
- The agents of a job start together and run independently
- They coordinate through storage or messages, in whatever way their images implement
- Workflows with several stages are several jobs, submitted in order

### Declarative Management
- Users declare desired state as Kubernetes resources
- System drives toward declared state through reconciliation loops

## Tenant Model

```
┌──────────────────────────────────────────────┐
│         Cluster                              │
│                                              │
│  ┌────────────────────────────────────────┐  │
│  │  Tenant A                              │  │
│  │  ├─ Namespace: muto-tenant-a           │  │
│  │  └─ Jobs: pipeline-a, ...              │  │
│  └────────────────────────────────────────┘  │
│                                              │
│  ┌────────────────────────────────────────┐  │
│  │  Tenant B                              │  │
│  │  ├─ Namespace: muto-tenant-b           │  │
│  │  └─ Jobs: analytics-b, ...             │  │
│  └────────────────────────────────────────┘  │
│                                              │
└──────────────────────────────────────────────┘
```

A Tenant has a required field `isolationTier` (`shared` or `dedicated`), but nothing acts on it, on either platform. On CloudFoundry, the operator's `CF_ISOLATION_TIER` variable decides whether tenants get a space in one shared org or an org each, for all tenants alike. See [Multi-Tenant Setup](../configuration/multi-tenant-setup.md).

## Data Flow: Job Execution

1. **User creates AgentJob** (via kubectl or the Kubernetes API) in the Tenant's namespace
2. **AgentJobReconciler calls the platform adapter** to start the agents
3. **Platform (K8s/CF) runs agents**
4. **AgentJobReconciler polls status** on a fixed requeue interval (not event-driven - see [Reconciler Configuration](../configuration/reconciler-config.md) for the real intervals)
5. **Job reaches a terminal phase**, status recorded

Whether and how agents themselves talk to each other over a message bus is up to the agent's own code. On Kubernetes, Muto injects `MUTO_TENANT`/`MUTO_ROLE`/`MUTO_JOB_ID`/`MUTO_MESSAGEBUS_TOPIC` into each container; on CloudFoundry, apps that Muto pushes get only the first two. Muto doesn't run or wire up NATS/Kafka itself (see [Message Bus Setup](../configuration/message-bus-setup.md)).

## Security Model

What's real today:
- Kubernetes RBAC for the operator's own cluster access, via static Helm-templated manifests
- A namespace per tenant on Kubernetes, or a space or org per tenant on CloudFoundry, without further isolation
- Credentials (CF, A2A tokens) are plain env vars/Secrets - no TLS, mTLS, or secret-manager integration is built in

See [:octicons-book-24: **Security Model**](./security-model.md) for the full picture, including what's deliberately not implemented.

## Related Documentation

- [:octicons-book-24: **Agent Lifecycle**](./agent-lifecycle.md) - Job state machine and transitions
- [:octicons-book-24: **Reconcilers**](./reconcilers.md) - Control loop architecture
- [:octicons-book-24: **Messaging**](./messaging.md) - Inter-agent communication
- [:octicons-book-24: **Platform Design**](./platform-design.md) - Adapter abstraction
- [:octicons-book-24: **Security Model**](./security-model.md) - Multi-tenancy and isolation
