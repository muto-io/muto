# Agent Lifecycle: State Machine and Job Transitions

An Agent Job goes through a well-defined lifecycle from creation to completion. Understanding the state machine is essential for monitoring, debugging, and building reliable multi-agent workflows.

This page describes `AgentJob` resources, which the operator runs. Jobs started through the [MCP server](../api-reference/mcp-tools.md) exist only in that server's memory and have a simpler lifecycle.

## Job State Machine

The state of a job is its `status.phase`:

```
(empty) ──► Pending ──► Running ──► Succeeded ──┐
                           │                    ├─(TTL passed)─► Terminating ──► deleted
                           └──────► Failed ─────┘
```

A job never goes back to an earlier phase. There is no phase for a cancelled job: cancelling a job means deleting it, which works in every phase.

### State Definitions

#### No phase
The operator hasn't accepted the job. It stays like this while its Tenant doesn't exist, or if the job isn't in the Tenant's `spec.namespace`. The reason is only in the operator's log.

#### Pending
The operator has accepted the job and is creating its agents: a Pod for each on Kubernetes, a task for each on CloudFoundry.

- If an agent can't be created, the job stays `Pending` and the operator keeps trying. Agents that already exist are kept and reused
- On CloudFoundry, the job also stays `Pending` while CF stages the image

#### Running
All agents have been created.

- This doesn't mean that every container has started. A Pod may still wait for a node or for its image, and a Pod whose image can't be pulled keeps the job `Running`
- The operator checks the agents every 5 seconds
- When one agent fails, the others continue

#### Succeeded
Every agent finished successfully: its container or task exited with code 0.

#### Failed
Every agent finished, and at least one failed.

- An agent fails when it exits with another code, or when its Pod or task is deleted before its result was recorded
- The status says which agents failed, but not why. For the reason, look at the Pod or task
- Failed agents and jobs aren't retried

#### Terminating
`ttlAfterCompletion` seconds have passed since the job finished. The operator deletes the agents, then the job itself. Without a TTL, a finished job stays until you delete it.

### Agent Results

An `AgentJob` keeps the result of each finished agent in `status.agentResults`, keyed by the agent ID, with the value `Succeeded` or `Failed`. The operator records a result the first time it sees it and does not ask the platform about that agent again, so removing a finished agent's Pod does not change the outcome of the job. A Pod that is deleted before its result was recorded counts as a failed agent.

## Detailed State Transitions

### Pending -> Running

```
Reconciliation:
1. Get the Tenant named in spec.tenantRef
2. Check that the job is in the Tenant's namespace
3. Set status.phase = Pending
4. For each agent that doesn't exist yet: PlatformAdapter.SpawnAgent()
   - K8s: create a Pod
   - CF: start a task on the role's runner app
5. If all agents exist:
   - status.phase = Running
   - status.startedAt, activeAgents, agentIDs, agentKeys
6. If one couldn't be created:
   - Record the agents that were, and try again later
```

All agents start together. There is no ordering between roles.

### Running -> Succeeded or Failed

```
Reconciliation, every 5 seconds:
1. For each agent without a recorded result: PlatformAdapter.AgentStatus()
   - K8s: Pod phase Succeeded or Failed, or Pod is gone (failed)
   - CF: task state SUCCEEDED, FAILED or CANCELING (failed),
     or task is gone (failed)
2. Save new results in status.agentResults
3. If all agents have finished:
   - status.phase = Succeeded, or Failed if any agent failed
   - status.completedAt = now
   - status.activeAgents = 0
```

### Succeeded or Failed -> deleted

```
Reconciliation, once ttlAfterCompletion seconds have passed:
1. status.phase = Terminating
2. PlatformAdapter.TerminateAgent() for each agent
3. Delete the AgentJob
```

The Pods' logs are deleted with the Pods.

### Cancellation

Cancel a job by deleting it, on both platforms:

```bash
kubectl delete agentjob my-job -n tenant-a
```

```
Reconciliation:
1. The finalizer muto.io/agentjob-cleanup holds the job back
2. PlatformAdapter.TerminateAgent() for each agent
   - K8s: delete the Pod; its container gets SIGTERM,
     and SIGKILL after 30 seconds if it is still running
   - CF: cancel the task
3. Remove the finalizer; the job disappears
```

The job keeps its phase until it is gone, and nothing about it remains afterwards. If the operator isn't running, the job waits for it before it disappears.

Don't cancel a job by deleting its Pods or by cancelling its CF tasks: the job then counts as `Failed`.

## Monitoring Job Lifecycle

### Status Queries

```bash
# Phase
kubectl get agentjob my-job -n tenant-a -o jsonpath='{.status.phase}'

# Full status
kubectl get agentjob my-job -n tenant-a -o json | jq '.status'
# Output:
# {
#   "agentIDs": ["tenant-a/my-job-processor"],
#   "agentKeys": ["processor/0"],
#   "agentResults": {"tenant-a/my-job-processor": "Succeeded"},
#   "completedAt": "2026-09-03T10:35:20Z",
#   "phase": "Succeeded",
#   "startedAt": "2026-09-03T10:30:10Z"
# }

# Follow the phase
kubectl get agentjob my-job -n tenant-a -w
```

The [CRD reference](../api-reference/crd-types.md#status_1) describes every status field. The status has no failure reasons, exit codes or conditions, and the operator emits no Kubernetes events for jobs. On Kubernetes, use the Pods for that:

```bash
# Exit codes, image pull errors and scheduling problems
kubectl describe pods -n tenant-a -l muto.io/job=my-job
```

### Observability

The operator exposes controller-runtime's reconcile metrics for the `agentjob` controller:

```
# AgentJob reconciliations by result
controller_runtime_reconcile_total{controller="agentjob",result="success"} 1
controller_runtime_reconcile_total{controller="agentjob",result="requeue_after"} 6

# AgentJob reconcile duration
controller_runtime_reconcile_time_seconds_count{controller="agentjob"} 7
```

Job-level metrics (`muto_jobs_total`, `muto_job_duration_seconds`, `muto_agents_running`, `muto_job_queue_depth`) and OpenTelemetry tracing across the reconcile/scheduler/platform-adapter path are available too. See [Monitoring and Observability](../operations/monitoring-observability.md).

## Common Patterns

### Waiting for Completion

`status.completedAt` is set when a job finishes, whether it succeeded or failed:

```bash
kubectl wait agentjob/my-job -n tenant-a \
  --for=jsonpath='{.status.completedAt}' --timeout=1h
kubectl get agentjob my-job -n tenant-a -o jsonpath='{.status.phase}'
```

Waiting for a field without giving a value needs a recent `kubectl`, such as 1.31. Programs can watch `AgentJob` resources through the Kubernetes API. Muto has no webhooks and sends no messages when a job changes.

### Retries

Muto retries its own work, such as creating a Pod, but never an agent that failed. Retry transient errors inside the agent, or submit the job again. See [Retries](../usage/scheduling-agent-jobs.md#retries).

### Timeouts

A job has no maximum run time. An agent that hangs keeps its job `Running` until you delete it, so limit the run time inside the agent. See [Timeouts](../usage/scheduling-agent-jobs.md#timeouts).

### Graceful Shutdown

An agent whose job is deleted gets SIGTERM. Handle it if the agent has work to save, and finish within 30 seconds on Kubernetes. A shell script as entrypoint should start the program with `exec`, so that the program receives the signal.

---

## Next Steps

- **[Reconcilers](./reconcilers.md)** - How reconciliation drives job lifecycle
- **[Platform Design](./platform-design.md)** - Platform-specific implementations
- **[Concepts (Job States)](../getting-started/concepts.md#job-states)** - Return to concepts
