# Best Practices for Agent Jobs

Guidelines for building reliable, efficient, and cost-effective Muto workflows in production.

The examples use a Tenant `tenant-a` with the namespace `tenant-a`; see [Creating a Simple Agent Job](./scheduling-agent-jobs.md#creating-a-simple-agent-job).

## Job Sizing and Resource Allocation

### Setting Requests and Limits

An `AgentJob` has no fields for CPU and memory, and Muto sets none on the Pods. Without them, an agent can use everything its node has. Set defaults for all agents of a tenant with a `LimitRange` in the tenant's namespace:

```yaml
apiVersion: v1
kind: LimitRange
metadata:
  name: agent-defaults
  namespace: tenant-a
spec:
  limits:
    - type: Container
      # Used when a container sets no requests
      defaultRequest:
        cpu: "500m"      # 0.5 CPU core
        memory: "512Mi"
      # Used when a container sets no limits
      default:
        cpu: "2"
        memory: "512Mi"
```

Kubernetes applies it to Pods created afterwards, so create it before the first job.

- **Requests**: The scheduler reserves these resources. Too low -> contention with other agents; too high -> wasted resources
- **Limits**: An agent that exceeds its memory limit is killed and counts as failed; one that reaches its CPU limit is slowed down

The defaults apply to every agent in the namespace. If some need much more than others, create a second Tenant with its own namespace and `LimitRange` for them:

```yaml
apiVersion: muto.io/v1alpha1
kind: Tenant
metadata:
  name: tenant-a-heavy
spec:
  namespace: tenant-a-heavy
  isolationTier: shared
  messageBus:
    type: nats
```

### Limiting a Tenant's Total

A `ResourceQuota` limits what all agents of a tenant use together:

```yaml
apiVersion: v1
kind: ResourceQuota
metadata:
  name: tenant-a-quota
  namespace: tenant-a
spec:
  hard:
    requests.cpu: "20"
    requests.memory: 40Gi
    pods: "50"
```

Kubernetes then only accepts Pods that have requests, so combine it with the `LimitRange`. When the quota is used up, the operator can't create further Pods: the job stays `Pending`, with the agents that were already created running, and the operator retries with growing pauses. Finished Pods no longer count against the quota, so the remaining agents start as earlier ones finish. If the running agents wait for the missing ones, or one agent alone exceeds the quota, the job stays `Pending`.

### Sizing Your Requests

#### CPU Sizing

1. **Profile your workload** on a test cluster
2. **Measure actual usage** during typical execution
3. **Add 20% buffer** for variance
4. **Set limit to 4x request** (allows burst, prevents runaway)

```bash
# Usage of a job's running agents (needs metrics-server)
kubectl top pods -n tenant-a -l muto.io/job=my-job

# Example output:
# NAME               CPU(cores)   MEMORY(bytes)
# my-job-processor   750m         512Mi

# Recommended request: 750m + 20% = 900m
# Recommended limit: 900m * 4 = 3600m (3.6 CPUs)
```

#### Memory Sizing

1. **Measure peak memory** during execution
2. **Add 30% buffer** for variance
3. **Set limit = request** (memory doesn't burst like CPU)

```bash
# Sample memory usage while the job runs, and set the request to peak + 30%
while true; do
  date
  kubectl top pods -n tenant-a -l muto.io/job=my-job --no-headers
  sleep 15
done
```

### Resource Limits by Workload Type

Starting points for a namespace's `LimitRange`:

| Workload | CPU Request | CPU Limit | Memory Request | Memory Limit |
|----------|-------------|-----------|----------------|--------------|
| I/O-bound (API calls, network) | 100-250m | 500m-1 | 64-256Mi | Same as request |
| CPU-bound (compute) | 500m-2 | 4-8 | 256Mi-1Gi | Same as request |
| Memory-bound (processing large files) | 250m-1 | 2-4 | 1Gi-4Gi | Same as request |
| Data-intensive ETL | 1-2 | 4-8 | 2Gi-8Gi | Same as request |

## Limiting the Run Time

A job has no timeout: an agent that hangs keeps it `Running` until you delete it.

1. **Limit every agent** inside its image, as shown in [Timeouts](./scheduling-agent-jobs.md#timeouts)
2. **Base the limit on measurements**, for example 20 minutes for a step that takes 10 to 15
3. **Limit waiting too**: an agent that waits for a message or another service needs a time limit for that
4. **Look for stuck jobs** from outside, because an agent whose Pod never starts can't stop itself

If a step regularly reaches its limit, split the work over more agents, or test with a sample of the data to find out why.

## Message Bus Optimization

You run the message bus yourself, and your agents connect to it; Muto only passes them a topic, and a gateway address and token if the Tenant's `messageBus.type` is `a2a`. These settings are therefore made on the bus and in your agents. See [Message Bus Setup](../configuration/message-bus-setup.md).

### Message Retention Strategy

Configure message retention based on your workflow:

```bash
# NATS: retention belongs to the JetStream stream.
# Keep messages for 1 day, and at most 1 GB
nats stream add workflow --subjects "tenant.tenant-a.workflow.>" \
  --storage file --max-age 24h --max-bytes 1GB --defaults

# Kafka: retention belongs to the topic
kafka-configs.sh --bootstrap-server localhost:9092 \
  --entity-type topics \
  --entity-name tenant.tenant-a.workflow \
  --alter \
  --add-config retention.ms=86400000
```

### Message Size Guidelines

Keep messages small for efficiency. Muto prescribes no format; send a reference to the data instead of the data itself:

```json
{
  "status": "complete",
  "dataPath": "s3://bucket/output.csv",
  "checksum": "abc123def456",
  "sizeBytes": 1048576
}
```

### Message Ordering and Idempotency

For reliable coordination:

1. **Design idempotent message handlers** (safe to process twice)
2. **Use message IDs** to track what's been processed
3. **Store processed message IDs** in a database or another place that outlives the Pod

This pattern ensures that even if a message is delivered multiple times, processing it again produces the same result.

## Monitoring and Observability

### Key Metrics to Track

See [Monitoring and Observability](../operations/monitoring-observability.md#available-metrics) for the full `muto_*` reference. Combine those with controller-runtime's built-in metrics for operator health, and container metrics (cAdvisor, kube-state-metrics) for agent resource usage:

```
# Reconciliation
controller_runtime_reconcile_total{controller="agentjob"}          # Reconciliations by result
controller_runtime_reconcile_errors_total{controller="agentjob"}   # Failed reconciliations
controller_runtime_reconcile_time_seconds{controller="agentjob"}   # Reconcile latency

# Backlog
workqueue_depth{controller="agentjob"}                             # Pending reconciliations
workqueue_queue_duration_seconds{controller="agentjob"}            # Time waiting in the queue

# Jobs and agents (muto_*)
muto_jobs_total{tenant="...",status="succeeded|failed"}            # AgentJobs that reached a terminal state
muto_job_duration_seconds{tenant="...",status="..."}               # AgentJob duration from start to completion
muto_agents_running{tenant="..."}                                  # Agents of Running AgentJobs
muto_job_queue_depth{tenant="..."}                                 # AgentJobs currently in the Running phase
```

### Alert Rules

The Helm chart has ready-made alerts, among others for the job failure rate and for tenants that have had at least one job `Running` for 30 minutes without a break, which can be one stuck job or a steady flow of short ones. They need the Prometheus Operator; turn them on with `metrics.prometheusRule.enabled=true`.

You can add your own for critical issues:

```yaml
# prometheus-rules.yaml
groups:
  - name: muto-alerts
    interval: 30s
    rules:
      # Alert: High reconcile error rate
      - alert: HighReconcileErrorRate
        expr: |
          sum by (controller) (rate(controller_runtime_reconcile_errors_total[5m])) /
          sum by (controller) (rate(controller_runtime_reconcile_total[5m])) > 0.05
        for: 5m
        annotations:
          summary: "More than 5% of reconciliations are failing"

      # Alert: Reconcile backlog
      - alert: ReconcileBacklog
        expr: sum by (controller) (workqueue_depth) > 100
        for: 10m
        annotations:
          summary: "Reconcile work queue is backing up"
```

### Logging Strategy

Let your agents write one JSON object per line, with the values of `MUTO_JOB_ID` and `MUTO_ROLE`:

```json
{"timestamp":"2026-09-03T10:30:45Z","level":"info","job":"data-pipeline","role":"processor","message":"Agent started"}
```

```bash
# Logs of one role
kubectl logs -n tenant-a -l muto.io/job=data-pipeline,muto.io/role=processor --tail=-1

# Errors of all agents of a job
kubectl logs -n tenant-a -l muto.io/job=data-pipeline --tail=-1 | jq 'select(.level=="error")'
```

The logs are deleted with the job, so collect them outside the cluster if you need them longer.

## Cost Optimization

### 1. Right-Size Resources

See [Sizing Your Requests](#sizing-your-requests) above. This is the biggest cost driver.

### 2. Run Jobs During Off-Peak Hours

Muto starts a job as soon as you create it, and has no priorities or schedules. Submit work that can wait at a time that suits you, from a scheduler you already have.

### 3. Combine Similar Work Into One Job

Ten agents that do the same work can be one job instead of ten, with one status to follow:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: bulk-processing
  namespace: tenant-a
spec:
  tenantRef: tenant-a
  trigger:
    type: manual
  agents:
    - role: processor
      image: registry.example.com/processor:v1.0.0
      maxReplicas: 10
```

Use separate jobs if you want to repeat a failed part on its own.

### 4. Cache Expensive Computations

Agents have no shared volume, and an agent's files are deleted with its Pod. Keep results that later jobs can use in object storage or a database, under a key made from the input:

```bash
set -e   # without this, a failed /app/compute would still fill the cache
# $input is the path of a local input file
key="s3://my-cache/$(sha256sum "$input" | cut -d' ' -f1).json"
if ! aws s3 cp "$key" /tmp/result.json; then
  /app/compute "$input" > /tmp/result.json
  aws s3 cp /tmp/result.json "$key"
fi
```

### 5. Delete Completed Jobs

Finished Pods use no CPU or memory, but they and their jobs stay in the cluster until deleted. Set a TTL on every job:

```yaml
spec:
  ttlAfterCompletion: 86400  # Delete 1 day after completion
  # 0 means never, not immediately.
  # The logs are deleted too, so leave time for debugging.
```

## Scaling Strategies

### Horizontal Scaling (More Agents)

For work that can be split, raise `maxReplicas`:

```yaml
spec:
  agents:
    - role: processor
      image: registry.example.com/processor:v1.0.0
      maxReplicas: 10   # before: 1
```

All of them start with the job, and nothing changes their number while it runs. Your image has to split the work, for example by the index in the Pod name; see [Fan-Out / Fan-In](./multi-agent-patterns.md#pattern-3-fan-out-fan-in).

### Vertical Scaling (Bigger Agents)

For work that can't be split, raise the defaults in the namespace's `LimitRange`, or run the job in the namespace of a Tenant with higher ones. See [Setting Requests and Limits](#setting-requests-and-limits). More CPU only helps if the program uses several threads.

### Cluster Capacity Planning

Monitor cluster utilization:

```bash
# Current reservations per node
kubectl describe nodes | grep -A 8 "Allocated resources"

# Agents that found no room
kubectl get pods -A -l muto.io/job --field-selector=status.phase=Pending
```

If average utilization is above 70%, plan to add nodes. If peak utilization is above 85%, you need more headroom.

A job whose Pods wait for a node is already `Running`, so its phase doesn't show that the cluster is full.

## Error Handling and Recovery

### Transient vs. Permanent Errors

Muto doesn't restart failed agents, so the agent has to tell the two apart:

- **Transient** errors, such as a network timeout or an unavailable service: retry inside the agent, a limited number of times. See [Retries](./scheduling-agent-jobs.md#retries).
- **Permanent** errors, such as invalid input, missing files or failed authorization: write the reason to the log and exit with a non-zero code right away.

### Idempotent Operations

You repeat a failed job by submitting it again, which starts all its agents again. Make them safe to repeat:

```bash
# Good: an upsert has the same result every time
psql "$db" -c "INSERT INTO results (id, value) VALUES (1, 'x')
  ON CONFLICT (id) DO UPDATE SET value = EXCLUDED.value"

# Bad: sends another email on each run
echo "Job completed" | mail -s "Report" user@example.com
```

## Testing and Validation

### Test Failure Behavior

The `postgres` image exits with an error when no password is configured, which makes it a quick test for your monitoring:

```bash
kubectl apply -f - << 'YAML'
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: failure-test
  namespace: tenant-a
spec:
  tenantRef: tenant-a
  trigger:
    type: manual
  agents:
    - role: failing
      image: postgres:16
YAML

# Reaches "Failed"
kubectl get agentjob failure-test -n tenant-a --watch

# The reason is only in the log
kubectl logs -n tenant-a failure-test-failing

kubectl delete agentjob failure-test -n tenant-a
```

### Test a Hanging Agent

`nginx` never exits, so this job stays `Running` until you delete it. Use it to check that you notice such jobs:

```bash
kubectl apply -f - << 'YAML'
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: hanging-test
  namespace: tenant-a
spec:
  tenantRef: tenant-a
  trigger:
    type: manual
  agents:
    - role: server
      image: nginx:stable
YAML

kubectl get agentjob hanging-test -n tenant-a
kubectl delete agentjob hanging-test -n tenant-a
```

Don't use `busybox:latest` for tests like these: Muto replaces the command of exactly that image with a 30-second sleep.

### Performance Testing

Write a manifest `job-template.yaml` with the name `load-test-JOB_ID` and the label `app: load-test`, and submit it several times:

```bash
for i in {0..9}; do
  sed "s/JOB_ID/$i/g" job-template.yaml | kubectl create -f -
done

# Follow the jobs
kubectl get agentjobs -n tenant-a -l app=load-test --watch

# Resource usage of all agents in the namespace
kubectl top pods -n tenant-a -l muto.io/job --sort-by=memory

# Clean up
kubectl delete agentjobs -n tenant-a -l app=load-test
```

## Documentation and Runbooks

### Job Definition Template

Create a template for your organization:

```yaml
# Template: standard-job.yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: CHANGE_ME              # lowercase letters, digits and hyphens
  namespace: CHANGE_ME         # the Tenant's spec.namespace
  labels:
    app: CHANGE_ME
    owner: CHANGE_ME
spec:
  tenantRef: CHANGE_ME
  trigger:
    type: manual
  agents:
    - role: processor
      image: registry.example.com/processor:CHANGE_ME   # an image that limits its own run time
  ttlAfterCompletion: 86400
```

### Runbook: Debugging a Failed Job

````markdown
## Problem: Job Failed in Production

### Step 1: Get Job Status
```bash
# agentResults shows which agent failed
kubectl get agentjob <job-name> -n <namespace> -o json | jq '.status'
```

### Step 2: Check Logs and Pods
```bash
kubectl logs -n <namespace> -l muto.io/job=<job-name> --prefix --tail=500
kubectl describe pods -n <namespace> -l muto.io/job=<job-name>
```

### Step 3: Common Issues
- **Own time limit reached**: Raise the limit in the image or optimize performance
- **OOMKilled**: Raise the memory limit in the namespace's LimitRange
- **Network error**: Check connectivity and message bus
- **Invalid input**: Validate input data format
- **Pod is gone**: A Pod deleted while running counts as failed

### Step 4: Recovery
- Save the logs, which are deleted with the job
- Fix the underlying issue
- Delete the old job: `kubectl delete agentjob <job-name> -n <namespace>`
- Resubmit: `kubectl create -f job.yaml`
````

## Next Steps

- **[Scheduling Agent Jobs](./scheduling-agent-jobs.md)** - Job specification reference
- **[Multi-Agent Patterns](./multi-agent-patterns.md)** - Orchestration patterns
- **[Multi-Tenant Setup](../configuration/multi-tenant-setup.md)** - Set up tenants and their namespaces

---
