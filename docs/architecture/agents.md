# Agent Model

An agent is a containerized workload that executes within a Muto job. This section describes how agents are defined, executed, and coordinated.

## What is an Agent?

An agent is:
- A **containerized application** (Docker image, OCI container)
- **Finite** - It does its work and exits; exit code 0 means success
- **Stateless** - Its local files are gone when it is deleted
- **Observable** - Its output is the log of its Pod or task

An agent executes a specific task:
- Extract data from a source
- Transform data in a pipeline
- Load results to a destination
- Coordinate with other agents, over a message bus that you run

## Agent Definition

Agents are declared in AgentJob specifications:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: data-pipeline
  namespace: acme-corp       # the Tenant's spec.namespace
spec:
  tenantRef: acme-corp
  trigger:
    type: manual
  agents:
    - role: extract          # Name of the role, passed to the agent as MUTO_ROLE
      image: acme/extract:v1 # Container image

    - role: transform        # Second role
      image: acme/transform:v1
      maxReplicas: 3         # Number of agents to start (default: 1)
```

This starts four agents at the same time: `data-pipeline-extract` and `data-pipeline-transform-0` to `-2`.

An agent has two more fields that depend on the platform: on CloudFoundry, `command` is required and `image` is optional; on Kubernetes, `image` is required and `command` is ignored. There are no fields for arguments, environment variables, Secrets, volumes, resources, retries or timeouts. See [What a Job Can't Set](../usage/scheduling-agent-jobs.md#what-a-job-cant-set) for alternatives.

### What an Agent Receives

On Kubernetes, the operator sets `MUTO_TENANT`, `MUTO_ROLE`, `MUTO_JOB_ID` and `MUTO_MESSAGEBUS_TOPIC` in every agent. On CloudFoundry, only apps that Muto pushes from an `image` get variables, and only `MUTO_TENANT` and `MUTO_ROLE`. See [What Agents Receive](../api-reference/message-api.md#what-agents-receive).

## Agent Lifecycle

An agent is a Pod on Kubernetes and a task on CloudFoundry, so its own state is the state of that Pod or task:

```
┌─────────┐
│ Pending │ (Waiting for a node or for its image)
└────┬────┘
     │
     ▼
┌─────────┐
│ Running │ (Executing on platform)
└────┬────┘
     │
     ├──────────────────┐
     │                  │
     ▼                  ▼
┌───────────┐     ┌────────┐
│ Succeeded │     │ Failed │ (Exit code non-zero, or deleted)
└───────────┘     └────────┘
```

Muto records only the last step, in the job's `status.agentResults`. A failed agent isn't restarted, and the other agents of the job continue. The job finishes when all its agents have. See [Agent Lifecycle](./agent-lifecycle.md) for the phases of the job.

## Agent Communication

Muto sends no messages between agents and doesn't run a message bus. Agents can work together in two ways:

- **Separate jobs, submitted in order.** Each agent writes its result to storage that the next one reads. This suits steps that depend on each other
- **Messages between the agents of one job**, over a bus such as NATS or Kafka that you run and your images connect to

For the second way, give the job a topic. Every agent of the job gets it, unchanged, in `MUTO_MESSAGEBUS_TOPIC` (on Kubernetes only):

```yaml
spec:
  messageBus:
    topic: tenant.acme-corp.data-pipeline
```

```
┌──────────────────────────────────────────────────────┐
│  Agent Job: data-pipeline                            │
│                                                      │
│  Extractor                       Transformer         │
│  │                               │                   │
│  ├─ extracts data                ├─ waits for        │
│  │                               │  "...extracted"   │
│  └─► publishes to                │                   │
│      tenant.acme-corp.           │                   │
│      data-pipeline.extracted ───►├─ processes data   │
│                                  │                   │
│                                  └─ exits            │
└──────────────────────────────────────────────────────┘
```

Starting topics with `tenant.<tenant>.` is a convention that nothing enforces. The names after it, and the content of the messages, are up to your agents. A message can be as simple as this:

```json
{
  "jobId": "data-pipeline",
  "role": "extract",
  "outputPath": "s3://bucket/data-pipeline/extracted.json"
}
```

See [Messaging](./messaging.md) for the design, and [Message-Driven Coordination](../usage/multi-agent-patterns.md#pattern-5-message-driven-coordination) for a working example.

## Resource Management

### Requests and Limits

An `AgentJob` can't set CPU or memory, and Muto sets none on the Pods it creates. Without a default from the namespace, an agent can use everything its node has.

- On Kubernetes, set defaults for a tenant's agents with a `LimitRange`, and a total with a `ResourceQuota`. See [Setting Requests and Limits](../usage/best-practices.md#setting-requests-and-limits)
- On CloudFoundry, tasks get the platform's default memory and disk. A space or org quota limits the total

### Storage

Agents should be **stateless** and store their output externally. Each agent has only its own filesystem, which agents of the same job can't share. Suitable places are:

- **Object storage** (S3, GCS) - Preferred for sharing data between agents
- **Databases** - For structured results
- **Ephemeral local storage** - For temporary scratch space only

Agents connect to these themselves; Muto has no storage integration.

## Reliability Patterns

### Idempotency

Agents should be **idempotent** - safe to run multiple times:

```
Good: Idempotent
- Agent checks if output already exists
- If exists, returns existing output (doesn't reprocess)
- Safe to run again without duplication

Bad: Non-idempotent
- Agent always processes input, increments counter
- Multiple runs cause incorrect results
```

This matters because the only way to repeat a failed job is to submit it again, which also runs the agents that had succeeded.

### Retries and Timeouts

Muto neither retries a failed agent nor stops one that runs too long. Do both inside the agent. See [Retries](../usage/scheduling-agent-jobs.md#retries) and [Timeouts](../usage/scheduling-agent-jobs.md#timeouts).

## Agent Coordination Patterns

### Sequential Execution

One job per step, submitted in order by a script of yours:

```
Job extract ──► Job transform ──► Job load
```

### Parallel Execution

One job with several agents, which all start together:

```
Job: process
     │
     ├──► process-worker-0
     ├──► process-worker-1
     └──► process-worker-2
```

### Fan-out/Fan-in

Three jobs, where the middle one has many agents:

```
Job split ──► Job process (10 workers) ──► Job consolidate
```

[Multi-Agent Patterns](../usage/multi-agent-patterns.md) has complete examples of each.

## Best Practices

### 1. Keep Agents Focused
- One responsibility per agent
- Avoid monolithic agents that do everything
- Compose workflows from simple agents

### 2. Design for Failure
- Expect network failures
- Implement retry logic in the agent
- Make operations idempotent
- Use timeouts to stop hangs, including when waiting for messages

### 3. Log Appropriately
- Write to stdout/stderr (platform captures)
- Structure logs for parsing
- Include the job name and role
- Collect logs elsewhere if you need them after the job is deleted

### 4. Handle Signals
- Listen for SIGTERM (graceful shutdown)
- Flush pending work before exit
- Clean up resources (close files, DB connections)
- Exit with code 0 only for success

### 5. Message Design
- Keep messages small (< 1MB)
- Use references (S3 paths) instead of embedding data
- Version message formats

## Running Local Agents

For development/testing, set the variables yourself:

```bash
docker run --rm \
  -e MUTO_TENANT=dev \
  -e MUTO_ROLE=processor \
  -e MUTO_JOB_ID=test-job \
  -e MUTO_MESSAGEBUS_TOPIC=tenant.dev.test-job \
  acme/processor:v1
```

## Related Documentation

- [:octicons-book-24: **Agent Lifecycle**](./agent-lifecycle.md) - Job state machine
- [:octicons-book-24: **Messaging Architecture**](./messaging.md) - Inter-agent communication
- [:octicons-book-24: **Best Practices**](../usage/best-practices.md) - Production guidance
