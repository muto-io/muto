# Scheduling Agent Jobs

Learn how to create, follow, cancel and clean up agent jobs in Muto.

## Overview

An `AgentJob` starts one or more agents and records whether they succeeded. Creating the resource is what starts the job: the operator starts all its agents right away, once. This guide covers the job lifecycle on Kubernetes: creation, execution, monitoring, and cleanup.

On Cloud Foundry each agent is a task instead of a Pod, and needs a `command`. See the [Cloud Foundry deployment guide](https://github.com/muto-io/muto/blob/main/deploy/cf/README.md#agent-runner-apps).

## Creating a Simple Agent Job

A job belongs to a [Tenant](../api-reference/crd-types.md#tenant), and must be in that Tenant's `spec.namespace`. Create the Tenant first:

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

```bash
kubectl apply -f tenant.yaml
kubectl wait tenant/tenant-a --for=jsonpath='{.status.ready}'=true --timeout=60s
```

The simplest job runs a single agent:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: my-job
  namespace: tenant-a       # the Tenant's spec.namespace
spec:
  tenantRef: tenant-a
  trigger:
    type: manual
  agents:
    - role: processor
      image: registry.example.com/processor:v1.0.0
```

Save it as `job.yaml` and create it:

```bash
kubectl create -f job.yaml
kubectl get agentjobs -n tenant-a
kubectl get pods -n tenant-a -l muto.io/job=my-job
```

To run the same job again, use a new name, or delete the old job first. Applying an unchanged manifest a second time doesn't start anything.

## Job Specification

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: data-pipeline            # Required, at most 63 characters
  namespace: tenant-a            # Required: the Tenant's spec.namespace
  labels:                        # Optional: for selecting jobs with kubectl -l
    app: data-pipeline
spec:
  tenantRef: tenant-a            # Required: name of the Tenant
  trigger:                       # Required
    type: manual
  agents:                        # Required: at least one
    - role: extractor            # Required: lowercase letters, digits and hyphens
      image: registry.example.com/extractor:v1.0.0
    - role: processor
      image: registry.example.com/processor:v1.0.0
      maxReplicas: 3             # Optional: how many to start (default: 1)
  messageBus:                    # Optional
    topic: tenant.tenant-a.data-pipeline
  ttlAfterCompletion: 3600       # Optional: seconds until cleanup (default: 0, keep)
```

- `trigger.type` also accepts `cron` and `event`, but they are not acted on: such a job starts right away, once, like any other. Use `manual`. To run jobs on a schedule, run `kubectl create` from a scheduler you already have.
- `maxReplicas` is the number of agents started, not an upper limit for scaling.
- The labels of the job are not copied to its Pods.

[CRD Type Reference](../api-reference/crd-types.md#agentjob) describes every field.

### What the Agent Receives

Muto runs the image with its own entrypoint and sets these variables:

| Variable | Value |
|---|---|
| `MUTO_TENANT` | `spec.tenantRef` |
| `MUTO_ROLE` | The agent's `role` |
| `MUTO_JOB_ID` | The job's name |
| `MUTO_MESSAGEBUS_TOPIC` | `spec.messageBus.topic`, unchanged; empty if you don't set it |

If the Tenant's `messageBus.type` is `a2a`, agents also get `MUTO_A2A_GATEWAY` and `MUTO_A2A_TOKEN`; see [A2A tenants](../api-reference/crd-types.md#a2a-tenants). On Cloud Foundry, agents get [fewer variables](../configuration/environment-variables.md#injected-into-agent-containers).

The Pod is named `<job>-<role>`, or `<job>-<role>-<index>` when a role has several agents. The Pod's name is also its hostname, so a replica can find its index, starting at 0:

```sh
index="${HOSTNAME##*-}"
```

This works while the Pod name has at most 63 characters; a longer one is cut off in the hostname.

### What a Job Can't Set

An `AgentJob` has no fields for the following. The API server rejects the unknown fields or drops them, depending on the client.

| Setting | What to do instead |
|---|---|
| Arguments, environment variables | Build them into the image. One image can serve several roles if its entrypoint looks at `MUTO_ROLE`. Derive input and output locations from `MUTO_JOB_ID`. |
| Secrets | Agents run as the namespace's `default` ServiceAccount. Allow it to read one Secret and read that through the Kubernetes API, or use the identity integration of your cloud. |
| CPU and memory | Set defaults for the namespace with a [`LimitRange`](./best-practices.md#setting-requests-and-limits). |
| Volumes | Each agent has only its own filesystem, which is gone when its Pod is deleted. Exchange data through object storage or a database. |
| Timeout | [Limit the run time in the agent](#timeouts). |
| Retries | [Retry in the agent, or submit the job again](#retries). |
| Order of the agents | All agents of a job start together. See [Multi-Agent Patterns](./multi-agent-patterns.md). |

## Job Lifecycle

```
(empty) ──► Pending ──► Running ──► Succeeded ──┐
                           │                    ├─(TTL passed)─► Terminating ──► deleted
                           └──────► Failed ─────┘
```

| Phase | Meaning |
|---|---|
| empty | The operator hasn't accepted the job. It stays like this while the Tenant doesn't exist or has another namespace. |
| `Pending` | Agents are being created. If one can't be created, the operator keeps trying. |
| `Running` | All agents were created. Their Pods may still be waiting, for example for their image. |
| `Succeeded` | Every agent exited with code 0. |
| `Failed` | Every agent finished, and at least one failed. |
| `Terminating` | The TTL has passed and the agents are being deleted. |

An agent finishes when its container exits. An agent that keeps running, such as a server, keeps its job `Running` until you delete the job. When one agent fails, the others continue, and the job becomes `Failed` once they have all finished.

## Timeouts

A job has no maximum run time. Limit it inside the agent, for example in its image:

```dockerfile
ENTRYPOINT ["timeout", "30m", "/app/process"]
```

After 30 minutes `timeout` stops the process and exits with code 124, so the agent counts as failed. This needs the GNU version of `timeout`, which Debian and Ubuntu images have. In Alpine images, install the `coreutils` package: BusyBox's own `timeout` can't stop a process that is the container's entrypoint.

This doesn't cover a Pod that never starts, for example because its image can't be pulled. To find jobs that have been `Running` for more than two hours:

```bash
kubectl get agentjobs -A -o json | jq -r '
  .items[]
  | select(.status.phase == "Running")
  | select((.status.startedAt | fromdateiso8601) < now - 7200)
  | "\(.metadata.namespace)/\(.metadata.name)"'
```

## Retries

Muto starts each agent once and doesn't restart failed ones. The operator does retry its own work, such as creating a Pod.

**Transient errors**, such as a network timeout, are best retried inside the agent:

```sh
#!/bin/sh
# When the job is deleted, stop the process or the pause that is running
trap 'kill -TERM "$pid"; wait "$pid"; exit 143' TERM

# Up to 4 attempts, with a growing pause between them
for delay in 5 15 45; do
  /app/process & pid=$!
  wait "$pid" && exit 0
  sleep "$delay" & pid=$!
  wait "$pid"
done
exec /app/process
```

Without the `trap`, a shell that is the container's entrypoint ignores the signal, and the process is killed after 30 seconds without a chance to clean up.

**A failed job** has to be submitted again. Save the logs first, because they are deleted with the job:

```bash
kubectl logs -n tenant-a -l muto.io/job=my-job --prefix --tail=-1 > my-job.log
```

Check that `my-job.log` has the output of every agent. If the command reports an error, for example because a container never started, the file can be incomplete. Then save the log of each Pod on its own with `kubectl logs -n tenant-a <pod-name>`.

When you have the logs you need, delete the job and create it again:

```bash
kubectl delete agentjob my-job -n tenant-a
kubectl create -f job.yaml
```

This starts all agents of the job again, including those that had succeeded. The new job stays `Pending` until the old Pods are gone.

- **Check idempotency**: Running an agent twice must be safe before you retry it
- **Don't retry permanent failures**: Invalid input, missing files and authorization errors don't go away
- **Limit the attempts**: Endless retries waste resources and hide the problem

## Monitoring Job Progress

### Status

```bash
# Phase and number of agents of each job
kubectl get agentjobs -n tenant-a --watch

# Phase only
kubectl get agentjob my-job -n tenant-a -o jsonpath='{.status.phase}'

# Full status
kubectl get agentjob my-job -n tenant-a -o json | jq '.status'
```

The status of a finished job looks like this:

```yaml
status:
  phase: Failed
  startedAt: "2026-09-03T10:30:45Z"
  completedAt: "2026-09-03T10:42:10Z"
  agentIDs:                        # <namespace>/<pod>
    - tenant-a/data-pipeline-extractor
    - tenant-a/data-pipeline-processor
  agentKeys:                       # <role>/<index>, in the same order
    - extractor/0
    - processor/0
  agentResults:
    tenant-a/data-pipeline-extractor: Succeeded
    tenant-a/data-pipeline-processor: Failed
```

While the job runs, `activeAgents` is the number of agents started. When the whole job has finished, the field is no longer in the status.

### Logs and Errors

An agent's output is its Pod's log:

```bash
# All agents of a job
kubectl logs -n tenant-a -l muto.io/job=my-job --prefix --tail=-1

# Follow one agent; its Pod is named <job>-<role>
kubectl logs -n tenant-a my-job-processor --follow

# Why a Pod doesn't start, or how it ended
kubectl describe pods -n tenant-a -l muto.io/job=my-job
```

The job's status contains no error messages, and the operator emits no events for it. If a job has no phase or stays `Pending`, look in the operator's log:

```bash
kubectl logs -n muto-system deployment/muto-operator | grep my-job
```

### Finding Jobs

`AgentJob` doesn't support field selectors on its status, so filter by phase with `jq`:

```bash
# Failed jobs
kubectl get agentjobs -n tenant-a -o json \
  | jq -r '.items[] | select(.status.phase == "Failed") | .metadata.name'

# Jobs with a label
kubectl get agentjobs -n tenant-a -l app=data-pipeline

# Newest jobs
kubectl get agentjobs -n tenant-a --sort-by=.metadata.creationTimestamp | tail -20
```

### Metrics

The operator exports `muto_jobs_total`, `muto_job_duration_seconds`, `muto_agents_running` and `muto_job_queue_depth` for each tenant. See [Monitoring and Observability](../operations/monitoring-observability.md#available-metrics).

## Cancellation

Cancel a job by deleting it:

```bash
# One job
kubectl delete agentjob my-job -n tenant-a

# All jobs with a label
kubectl delete agentjobs -n tenant-a -l app=data-pipeline
```

The operator deletes the job's Pods, then the job disappears. There is no "cancelled" phase, and nothing remains to look at afterwards.

Each running agent receives `SIGTERM`, and `SIGKILL` 30 seconds later if it is still running. `kubectl delete agentjob --grace-period` doesn't change this, because it applies to the job and not to its Pods. A shell script as entrypoint should start the program with `exec`, so that the program gets the signal.

## Cleanup

A finished job and its Pods stay in the cluster until they are deleted. `ttlAfterCompletion` does that automatically, for failed jobs too:

| `ttlAfterCompletion` | Effect |
|---|---|
| `0` or not set | Never deleted automatically |
| `3600` | Deleted 1 hour after completion |
| `86400` | Deleted 1 day after completion |

The logs go with the Pods. Collect them elsewhere, or choose a TTL that leaves time to read them.

To delete the jobs that finished more than 7 days ago by hand:

```bash
kubectl get agentjobs -n tenant-a -o json | jq -r '
  .items[]
  | select(.status.completedAt != null)
  | select((.status.completedAt | fromdateiso8601) < now - 7 * 86400)
  | .metadata.name' | xargs -r kubectl delete agentjob -n tenant-a
```

## Complete Job Example

Three workers process one part of a data set each, next to an agent that reports progress:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: import-2026-09-03
  namespace: tenant-a
  labels:
    app: data-import
spec:
  tenantRef: tenant-a
  trigger:
    type: manual
  agents:
    - role: worker
      image: registry.example.com/import-worker:v2.1.0
      maxReplicas: 3
    - role: reporter
      image: registry.example.com/import-reporter:v1.2.0
  messageBus:
    topic: tenant.tenant-a.data-import
  ttlAfterCompletion: 86400
```

This starts the Pods `import-2026-09-03-worker-0` to `-2` and `import-2026-09-03-reporter`. How the workers split the data and tell the reporter about progress is up to your images; Muto sends no messages itself. The reporter has to exit when the workers are done, or the job never finishes.

## Next Steps

- **[Multi-Agent Patterns](./multi-agent-patterns.md)** - Build complex workflows
- **[Best Practices](./best-practices.md)** - Optimize job performance
- **[Example: Simple Job](./examples/simple-job.md)** - Run a first job

---
