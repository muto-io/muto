# What is Muto?

Muto is a Kubernetes-native agent scheduler and orchestrator for multi-agent AI workloads.

> The name comes from the Godzilla universe: M.U.T.O. (Massive Unidentified Terrestrial Organism) - a creature that consumes energy and adapts. Fitting for a scheduler that consumes workloads and adapts to multi-tenant demand.

## The Problem

Running multiple AI agents across distributed platforms is complex:

- **Multi-platform headache**: You need to support both Kubernetes and CloudFoundry, but they have different APIs and operational models
- **Lifecycle tracking**: Someone has to start the agents, notice when they finish or fail, and clean up after them
- **Tenant separation**: In multi-tenant environments, each tenant's agents need a place of their own
- **Integration friction**: LLMs need a way to start and follow agents themselves

## What Muto Solves

Muto provides a unified framework for:

- **Multi-platform support**: Run agents on Kubernetes or CloudFoundry with the same resources
- **Job tracking**: One status for all agents of a job, and automatic cleanup after completion
- **Tenant separation**: A namespace, org or space for each tenant
- **Operational efficiency**: Metrics, structured logs, health checks, and automated reconciliation
- **LLM integration**: An MCP server through which Claude and other clients start agents
- **Kubernetes-native**: CRD-based definitions, controller pattern, standard Kubernetes tooling

## Who Should Use Muto

| Role | Use Case |
|------|----------|
| **AI/ML Engineers** | Run agents as jobs without writing Pod manifests or CF tasks |
| **Platform Teams** | Provide unified agent execution on Kubernetes and CloudFoundry |
| **SREs/Operators** | Operate agent workloads with built-in metrics, alerts and health checks |
| **DevOps Engineers** | Integrate agents into existing infrastructure with familiar tools (kubectl, Helm, etc.) |

## Key Features

### Multi-Platform Agnostic

Agents run as Pods on Kubernetes or as tasks on CloudFoundry, defined by the same `AgentJob` resource. An operator serves one of the two, chosen with [`MUTO_PLATFORM`](../configuration/environment-variables.md#muto_platform). It keeps its resources in a Kubernetes API in both cases.

### Building Blocks for Coordination

Muto starts all agents of a job together and records when each has finished. From that you can build:
- Parallel execution (several agents in one job)
- Sequential workflows (a script submits one job after another)
- Fan-out/fan-in patterns (distribute work, aggregate results)
- Message-driven coordination (your agents exchange messages over a message bus that you run)

See [Multi-Agent Patterns](../usage/multi-agent-patterns.md).

### Tenants

Each tenant has:
- A separate namespace (Kubernetes), or an org or space (CloudFoundry)
- Labels on its Pods and on Muto's metrics

Access control, quotas and network policies between tenants are up to you, see [Multi-Tenant Setup](../configuration/multi-tenant-setup.md#what-you-still-have-to-set-up-yourself).

### Observable

- Kubernetes liveness and readiness probes (`/healthz`, `/readyz`)
- Prometheus metrics for reconcile rate, errors, latency and work queues (controller-runtime built-in), plus Muto-specific job metrics (`muto_jobs_total`, `muto_job_duration_seconds`, `muto_agents_running`, `muto_job_queue_depth`)
- Structured operator logs (JSON by default, `MUTO_LOG_FORMAT=console` for key/value)
- OpenTelemetry tracing and OTLP metrics export (off by default — see [Monitoring and Observability](../operations/monitoring-observability.md#distributed-tracing))

### Extensible Architecture

- [Your own controllers](../usage/examples/custom-reconciler.md) can watch and create Muto's resources
- MCP server for Claude/LLM integration

### Reliable Operation

- Declarative state management (Kubernetes reconciliation pattern)
- The operator retries its own work, such as creating a Pod. Failed agents aren't restarted, see [Retries](../usage/scheduling-agent-jobs.md#retries)
- Several operator replicas with leader election

## Platform Support

| Feature | Kubernetes | CloudFoundry |
|---------|:-----------:|:------------:|
| Agent Deployment | ✅ | ✅ |
| Several Agents per Job | ✅ | ✅ |
| Separate Namespace/Space per Tenant | ✅ | ✅ |
| Message Bus Topic Passed to Agents | ✅ | - |
| Metrics Export | ✅ | ✅ |
| Helm Chart | ✅ | ✅ (runs the operator on Kubernetes, the agents on CloudFoundry) |

## Architecture at a Glance

```
┌──────────────────────────────┐     ┌──────────────────────────────┐
│ kubectl                      │     │ Claude / MCP client          │
└──────────────┬───────────────┘     └──────────────┬───────────────┘
               │ Tenant, AgentJob                   │ schedule_agent_job, ...
┌──────────────▼───────────────┐     ┌──────────────▼───────────────┐
│ Muto Operator                │     │ Muto MCP Server              │
│ ├─ TenantReconciler          │     │ └─ Scheduler (in memory)     │
│ ├─ AgentJobReconciler        │     └──────────────┬───────────────┘
│ └─ AgentFleetReconciler      │                    │
└──────┬────────────────┬──────┘                    │
       │                │                           │
       │ MUTO_PLATFORM  │ MUTO_PLATFORM             │
       │ = cf           │ = k8s                     │
       ▼                ▼                           ▼
┌──────────────┐ ┌──────────────────────────────────────────────────┐
│ CloudFoundry │ │ Kubernetes                                       │
│ └─ Tasks     │ │ └─ Pods                                          │
└──────────────┘ └──────────────────────────────────────────────────┘
```

## Next Steps

1. **[Core Concepts](../getting-started/concepts.md)** - Understand key Muto concepts
2. **[Quick Start](../getting-started/quick-start.md)** - Get running in 5 minutes
3. **[Installation](../getting-started/installation.md)** - Detailed setup instructions
4. **[Architecture Overview](../getting-started/architecture-overview.md)** - How the parts work together

---
