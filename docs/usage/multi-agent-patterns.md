# Multi-Agent Orchestration Patterns

Common patterns for coordinating multiple agents to build complex workflows.

## Overview

Muto starts all agents of an `AgentJob` together and records when each has finished. It doesn't order agents, pass results between them, or send messages. That leaves two ways to build a workflow:

- **Several jobs, submitted in order.** A script submits a job, waits for it, and submits the next. This suits steps that depend on each other's results.
- **One job whose agents coordinate themselves.** The agents exchange messages, which your images send and receive, over a message bus that you run.

Agents don't share a filesystem, so in both cases they exchange data through storage they can all reach, such as object storage or a database.

The examples use a Tenant `tenant-a` with the namespace `tenant-a`; see [Creating a Simple Agent Job](./scheduling-agent-jobs.md#creating-a-simple-agent-job). The images are placeholders for your own.

## Pattern 1: Sequential Execution

Run agents one after another, each using the previous one's output.

```
Job extract → Job transform → Job aggregate → Done
     ↓             ↓                ↓
  Output 1    Input: Output 1  Input: Output 2
              Output 2         Output 3
```

### Sequential Execution Example

Write one manifest per step, with a placeholder `RUN_ID` in the name so that each run creates new jobs. This is `extract.yaml`; `transform.yaml` and `aggregate.yaml` differ in the name, role and image:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: extract-RUN_ID
  namespace: tenant-a
  labels:
    run: run-RUN_ID
spec:
  tenantRef: tenant-a
  trigger:
    type: manual
  agents:
    - role: extractor
      image: registry.example.com/extractor:v1.0.0
  ttlAfterCompletion: 86400
```

This script submits them in order, and stops when a job doesn't succeed:

```bash
#!/usr/bin/env bash
set -euo pipefail

run=$(date +%Y%m%d%H%M%S)

# Submit <step>.yaml and wait until the job has finished
run_job() {
  local job="$1-$run" phase
  sed "s/RUN_ID/$run/g" "$1.yaml" | kubectl create -f -
  kubectl wait "agentjob/$job" -n tenant-a \
    --for=jsonpath='{.status.completedAt}' --timeout=1h
  phase=$(kubectl get agentjob "$job" -n tenant-a -o jsonpath='{.status.phase}')
  echo "$job: $phase"
  [ "$phase" = Succeeded ]
}

run_job extract
run_job transform
run_job aggregate
```

The script waits for `completedAt` because it is set for failed jobs too; waiting for the phase `Succeeded` would sit out the whole timeout after a failure. Waiting for a field without giving a value needs a recent `kubectl`, such as 1.31. If the wait times out, the job itself keeps running until you delete it.

Each agent gets its job's name in `MUTO_JOB_ID`. The part after the last hyphen is the run ID, which the steps can use to find each other's data:

```sh
run="${MUTO_JOB_ID##*-}"
input="s3://my-bucket/$run/extracted.json"
output="s3://my-bucket/$run/transformed.json"
```

### When to Use

- Data transformation pipelines
- Multi-stage processing workflows
- Where each stage significantly reduces data volume

### Advantages

- Simple to reason about
- Easy to debug: each step has its own job, status and logs
- After a failure you can repeat one step by hand, with the same run ID, without the steps before it. Save its logs and delete the failed job first, because the new one has the same name

### Disadvantages

- Slow (no parallelism)
- Something outside Muto has to run the script until the last step

---

## Pattern 2: Parallel Execution

Run multiple agents concurrently, each processing independently.

```
        ┌─ Agent A ─┐
        │           │
 Start ─┤─ Agent B ─├─ Job finished
        │           │
        └─ Agent C ─┘
```

### Parallel Execution Example

This is what a job with several agents does. Use a role for each kind of work, and `maxReplicas` to start several agents of a kind:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: parallel-processing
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
    - role: checker
      image: registry.example.com/checker:v1.0.0
      maxReplicas: 3
```

This starts five Pods. The job is `Succeeded` when all five have exited with code 0, and `Failed` when all have finished and at least one failed.

To combine the results, submit another job afterwards, as in [pattern 3](#pattern-3-fan-out-fan-in).

### When to Use

- Independent data processing
- Multiple API calls to combine
- Load testing and stress testing

### Advantages

- Fast (full parallelism)
- One resource to submit, follow and delete

### Disadvantages

- One failed agent makes the whole job `Failed`, and you can't repeat only that agent
- The job takes as long as its slowest agent

---

## Pattern 3: Fan-Out / Fan-In

Distribute work across many agents, then consolidate results.

```
      Job split
          │
          ▼
┌──── Job process ────┐
│ worker-0 … worker-9 │
└─────────┬───────────┘
          ▼
   Job consolidate
```

### Fan-Out/Fan-In Example

Three jobs in order, where the middle one has many agents. The first writes the input as 10 chunks to storage. This is the second, `process.yaml`:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: process-RUN_ID
  namespace: tenant-a
  labels:
    run: run-RUN_ID
spec:
  tenantRef: tenant-a
  trigger:
    type: manual
  agents:
    - role: worker
      image: registry.example.com/worker:v1.0.0
      maxReplicas: 10
  ttlAfterCompletion: 86400
```

Its Pods are named `process-<run>-worker-0` to `process-<run>-worker-9`. The Pod name is also the hostname, so each worker can work out which chunk is its own. In the worker image:

```sh
#!/bin/sh
set -e
run="${MUTO_JOB_ID##*-}"
index="${HOSTNAME##*-}"
exec /app/process-chunk \
  --input "s3://my-bucket/$run/chunks/$index.csv" \
  --output "s3://my-bucket/$run/results/$index.json"
```

Submit the jobs with the `run_job` function from [pattern 1](#sequential-execution-example), and manifests `split.yaml` and `consolidate.yaml` for the other two:

```bash
run_job split
run_job process
run_job consolidate
```

A worker isn't told how many workers there are, so the number of chunks has to match `maxReplicas`. The Pod name must have at most 63 characters, or the hostname loses the index.

### When to Use

- Large-scale data processing
- Map-reduce style workflows
- Batch processing with many independent units

### Advantages

- Scales to many workers
- Results are only consolidated when every worker succeeded

### Disadvantages

- Requires careful chunking logic: the largest chunk decides how long the step takes
- After a failed worker, the whole step has to run again

---

## Pattern 4: Conditional Execution

Run different agents based on conditions.

```
     Job analyze
          │
          ▼
  Script reads result
      /       \
     ▼         ▼
Job large   Job small
```

### Conditional Execution Example

Muto has no conditions, and a job's status only says whether its agents succeeded. Let the first agent print its decision as the last line of its output, and let the script choose the next job:

```bash
# Uses run_job from pattern 1. The agent in analyze.yaml has the role
# "analyzer", so its Pod is named analyze-<run>-analyzer.
run_job analyze
decision=$(kubectl logs -n tenant-a "analyze-$run-analyzer" --tail=1)

case "$decision" in
  large) run_job process-large ;;
  small) run_job process-small ;;
  *) echo "unexpected decision: $decision" >&2; exit 1 ;;
esac
```

The log is there until the job is deleted, so don't give `analyze.yaml` a very short `ttlAfterCompletion`.

The same works for a fallback when a job fails:

```bash
run_job process-fast || run_job process-thorough
```

The fallback also starts when `run_job` gives up waiting after its timeout. The first job is then still running beside it, so limit the run time in its agents to less than that timeout.

### When to Use

- Different processing based on data characteristics
- Error recovery with fallback paths

### Advantages

- Only the agents that are needed are started
- The decision is visible in the script and the log

### Disadvantages

- Harder to test all paths
- The script and the agent have to agree on the possible decisions

---

## Pattern 5: Message-Driven Coordination

Agents of one job coordinate via a message bus.

```
Producer                 Message Bus                Processor
  │                           │                         │
  ├─ extract data             │◄── wait for "extracted" ┤
  ├─ publish "extracted" ────►│                         │
  │                           ├────────────────────────►│
  └─ exit                     │                         ├─ process data
                              │                         └─ exit
```

### Message-Driven Example

You run the message bus yourself; Muto doesn't deploy one or connect to it. Agents get the topic in `MUTO_MESSAGEBUS_TOPIC`, but not the address or credentials, so build those into the image or let the agent look them up.

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: message-driven-workflow
  namespace: tenant-a
spec:
  tenantRef: tenant-a
  trigger:
    type: manual
  agents:
    - role: producer
      image: registry.example.com/producer:v1.0.0
    - role: processor
      image: registry.example.com/processor:v1.0.0
  messageBus:
    topic: tenant.tenant-a.data-pipeline
```

Muto passes the topic on unchanged. Starting it with `tenant.<tenant>.` is a convention that keeps tenants apart; nothing enforces it.

This example uses NATS and its [`nats` command](https://github.com/nats-io/natscli). The agents start at the same time, and the producer may publish before the processor listens. Use a JetStream stream, which keeps the messages, and create it and its consumer before the first job:

```bash
nats stream add data-pipeline --subjects "tenant.tenant-a.data-pipeline.>" \
  --storage file --max-age 24h --defaults
nats consumer add data-pipeline processor \
  --filter "tenant.tenant-a.data-pipeline.extracted" --pull --defaults
```

The entrypoint of the producer image. The `nats` command reads the server address from `NATS_URL`:

```sh
#!/bin/sh
set -e
export NATS_URL="nats://nats.messaging:4222"
output="s3://my-bucket/$MUTO_JOB_ID/extracted.json"

/app/extract --output "$output"
nats pub --jetstream "$MUTO_MESSAGEBUS_TOPIC.extracted" "$output"
```

The entrypoint of the processor image:

```sh
#!/bin/sh
set -e
export NATS_URL="nats://nats.messaging:4222"

# Wait up to 30 minutes for the producer; fails if no message arrives
input=$(nats consumer next data-pipeline processor --raw --timeout 30m)
exec /app/process --input "$input"
```

If the producer fails, Muto doesn't tell the processor. The time limit on waiting makes sure that the job finishes anyway.

`nats consumer next` acknowledges the message when it arrives, so a message isn't delivered again if the processor fails later. After a failed run, remove what is left of it before you submit the job again:

```bash
nats stream purge data-pipeline --force
```

Several agents that read from the same consumer share the messages: each message goes to one of them. Use this when chunks of work differ too much in size for the fixed split of pattern 3. For jobs that run at the same time, use a stream and topic for each.

### When to Use

- Agents that exchange more than one result while they run
- Loose coupling between components
- Integration with external event streams

### Advantages

- A later stage can start with the first results, before an earlier one has finished
- No script has to stay running

### Disadvantages

- Requires message bus infrastructure
- Waiting agents occupy resources
- Your agents have to handle lost, repeated and late messages

---

## Pattern Comparison

| Pattern | Jobs | Parallelism | Ordered by | Complexity |
|---------|------|-------------|------------|-----------|
| Sequential | One per step | None | Your script | Low |
| Parallel | One | Full | Not ordered | Low |
| Fan-out/Fan-in | One per step | Within a step | Your script | Medium |
| Conditional | One per step | None | Your script | Medium |
| Message-driven | One | Full | Your agents' messages | High |

---

## Best Practices for Multi-Agent Workflows

### 1. Don't Rely on the Order of Agents

The order of the `agents` list has no effect on which agent runs first. An agent that needs another one's result has to wait for it, or belong in a later job.

### 2. Idempotent Operations

Running a job again starts all its agents again, so make them safe to repeat. Write results under a fixed name, and only when they are complete:

```bash
# Good: skip work that is already done, and never leave half a result
set -e   # without this, a failed /app/process would still upload its output
output="s3://my-bucket/$run/result.json"
if aws s3 ls "$output" > /dev/null; then
  echo "Already processed"
else
  /app/process > /tmp/result.json
  aws s3 cp /tmp/result.json "$output"
fi
```

A file in the agent's own filesystem doesn't help here: the next run has a new Pod.

### 3. Pass References, Not Data

Put intermediate results into shared storage, and only their location into messages. See [Message Size Guidelines](./best-practices.md#message-size-guidelines).

### 4. Error Handling

- Limit how long an agent waits or works. A job has no timeout, and one agent that hangs keeps it `Running`. See [Timeouts](./scheduling-agent-jobs.md#timeouts).
- Exit with a non-zero code on failure. That is the only thing Muto learns about the result.
- Retry transient errors inside the agent. See [Retries](./scheduling-agent-jobs.md#retries).

### 5. Resource Allocation

Requests and limits are set for a whole namespace, not for a role. To give heavy and light agents different defaults, run them as jobs of different Tenants. See [Setting Requests and Limits](./best-practices.md#setting-requests-and-limits).

### 6. Monitoring Workflow Progress

```bash
# All jobs of a run, by the label set in the manifests
kubectl get agentjobs -n tenant-a -l run=run-20260903103045

# Which agents of a job have finished
kubectl get agentjob parallel-processing -n tenant-a -o json | jq '.status.agentResults'

# Start and end of each agent, to find the slow ones
kubectl get pods -n tenant-a -l muto.io/job=parallel-processing -o json | jq '
  .items[] | {name: .metadata.name, state: .status.containerStatuses[0].state}'

# Resource usage of running agents (needs metrics-server)
kubectl top pods -n tenant-a -l muto.io/job=parallel-processing
```

---

## Next Steps

- [Message Bus Patterns](./examples/messaging-patterns.md): publish and subscribe, request and reply, dead letters
- [Error Handling and Recovery](./examples/error-handling.md)
- **[Scheduling Agent Jobs](./scheduling-agent-jobs.md)** - Job configuration details
- **[Best Practices](./best-practices.md)** - Optimize workflow performance
- **[Examples](./examples/multi-agent-workflow.md)** - See complex workflow example
- **[Configuration](../configuration/multi-tenant-setup.md)** - Multi-tenant orchestration

---
