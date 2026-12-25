# Performance Tuning and Scaling

What limits the throughput of Muto, what you can change, and how to measure it.

## Overview

| Factor | What it limits |
|---|---|
| Cluster capacity | How many agents run at the same time |
| Image size and start-up time | How fast an agent starts to work |
| Operator | How fast jobs are started and their end is noticed |
| Your message bus | How fast your agents exchange messages, if they do |

There are no published benchmarks. [Measure](#load-testing) with your own images and cluster.

## How the Operator Works Through Jobs

The reconcilers have nothing to tune: worker count, requeue intervals and backoff are fixed. See [Reconciler Configuration](../configuration/reconciler-config.md).

- The operator handles one `AgentJob` at a time, and creates the agents of a job one after another. Many jobs created at once are started in turn.
- It checks each agent of a running job every 5 seconds, with one API request per agent. The load grows with the number of agents that run at the same time, not only with the number of jobs.
- A job's end is noticed up to 5 seconds late, or later if the operator is behind.

This means for your jobs:

- Combine very short pieces of work into one agent. An agent that works for one second still costs a Pod start and up to 5 seconds until its job is finished.
- Set `ttlAfterCompletion`, so that finished jobs and their Pods are deleted. The operator keeps every job in memory, and the API server stores them.

## Resource Allocation

### Operator Resources

The chart's defaults are requests of `100m` CPU and `64Mi` memory, and limits of `500m` and `128Mi`. To change them, set them in your `values.yaml`:

```yaml
resources:
  requests:
    cpu: 200m
    memory: 128Mi
  limits:
    cpu: "1"
    memory: 512Mi
```

Then [upgrade the release](../deployment/kubernetes/install.md#upgrade-muto). A change made with `kubectl edit` is lost with the next upgrade.

These numbers are an example, not a recommendation. Choose yours from the usage under load:

```bash
kubectl top pods -n muto-system
```

A container that exceeds its memory limit is killed and restarted, so leave room above the highest usage.

### Agent Pod Resources

`AgentJob` has no resource fields, and Muto sets no requests or limits on agent Pods. To set defaults or limits, apply a Kubernetes `LimitRange` to the tenant's namespace; see [Setting Requests and Limits](../usage/best-practices.md#setting-requests-and-limits). Without requests, the scheduler can put too many agents on one node.

## Scaling

### Operator Replicas

Extra operator replicas (`replicaCount`, default `1`) are for availability, not throughput: the leader does all reconciling and the others stand by.

### Agents

`maxReplicas` is the number of agents that a job starts for a role, all at once. Nothing scales them later.

### Nodes

If agent Pods stay `Pending` because no node has room, add nodes or use the autoscaler of your cluster:

```bash
kubectl get pods -A -l muto.io/tenant --field-selector status.phase=Pending
kubectl top nodes
```

An autoscaler that removes nodes evicts Pods, and an evicted agent fails its job. With the Kubernetes Cluster Autoscaler, Pods without a controller, such as agents, keep their node from being removed by default.

More nodes don't make the operator faster.

## Message Bus

Muto neither runs a message bus nor connects to one, so there is nothing to tune in Muto. Tune the broker with its own documentation:

- [NATS: JetStream](https://docs.nats.io/nats-concepts/jetstream) and [server configuration](https://docs.nats.io/running-a-nats-service/configuration)
- [Kafka: configuration](https://kafka.apache.org/documentation/#configuration)

If your agents use Muto's Go package for Kafka, give their topics **one partition**. Its `Subscribe` reads only partition 0, so messages in other partitions are never received. For more partitions, use a Kafka client with consumer groups. See [Message Bus Setup](../configuration/message-bus-setup.md#using-mutos-go-packages-in-an-agent).

## Load Testing

This script starts many small jobs and measures how long it takes until all have finished. It creates a Tenant and a namespace, both named `load-test`.

Run it on a test cluster: each job is a Pod, and they compete with your other workloads. Check where you are connected with `kubectl config current-context`.

```bash
#!/usr/bin/env bash
# load-test.sh - start NUM_JOBS jobs and wait until they have finished
set -euo pipefail
NUM_JOBS="${1:-100}"
TIMEOUT="${2:-1800}"   # seconds

kubectl apply -f - <<EOF
apiVersion: muto.io/v1alpha1
kind: Tenant
metadata:
  name: load-test
spec:
  namespace: load-test
  isolationTier: shared
  messageBus:
    type: nats
EOF
kubectl wait tenant/load-test --for=jsonpath='{.status.ready}'=true --timeout=60s

start=$(date +%s)
for i in $(seq 1 "$NUM_JOBS"); do
  cat <<EOF
---
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: load-test-$i
  namespace: load-test
spec:
  tenantRef: load-test
  trigger:
    type: manual
  agents:
    - role: worker
      image: hello-world:latest
EOF
done | kubectl create -f - > /dev/null

finished=0
while true; do
  phases=$(kubectl get agentjobs -n load-test -o json | jq -r '.items[].status.phase')
  succeeded=$(grep -c '^Succeeded$' <<< "$phases" || true)
  failed=$(grep -c '^Failed$' <<< "$phases" || true)
  finished=$((succeeded + failed))
  seconds=$(($(date +%s) - start))
  echo "$seconds s: $succeeded succeeded, $failed failed, $((NUM_JOBS - finished)) left"
  [ "$finished" -ge "$NUM_JOBS" ] && break
  if [ "$seconds" -ge "$TIMEOUT" ]; then
    echo "Timeout" >&2
    exit 1
  fi
  sleep 5
done

[ "$seconds" -gt 0 ] || seconds=1
echo "Throughput: $((NUM_JOBS * 60 / seconds)) jobs/minute"
```

`hello-world` prints a message and exits, so this measures Muto and the cluster, not your agents. Replace the image with your own for realistic numbers. Images from Docker Hub are subject to its pull limits.

Delete the jobs, the Tenant and the namespace before you run the script again:

```bash
kubectl delete agentjobs --all -n load-test
kubectl delete tenant load-test --wait=false
kubectl patch tenant load-test --type merge -p '{"metadata":{"finalizers":null}}'
kubectl delete namespace load-test
```

### Metrics to Monitor

During load testing, watch these:

```promql
# Jobs finished per minute
sum by (status) (rate(muto_jobs_total[5m])) * 60

# P95 time from start to completion of a job
histogram_quantile(0.95, sum by (le) (rate(muto_job_duration_seconds_bucket[5m])))

# Jobs waiting to be reconciled: if this keeps growing, the operator is behind
sum by (controller) (workqueue_depth)

# P95 time a job waits before it is reconciled
histogram_quantile(0.95, sum by (le) (rate(workqueue_queue_duration_seconds_bucket{controller="agentjob"}[5m])))

# P95 AgentJob reconcile duration
histogram_quantile(0.95, sum by (le) (rate(controller_runtime_reconcile_time_seconds_bucket{controller="agentjob"}[5m])))

# Reconciliation errors per second
sum by (controller) (rate(controller_runtime_reconcile_errors_total[5m]))

# Operator CPU and memory usage
rate(container_cpu_usage_seconds_total{namespace="muto-system", container="muto-operator"}[5m])
container_memory_working_set_bytes{namespace="muto-system", container="muto-operator"}
```

## Common Scenarios

### The Operator Is Close to Its CPU or Memory Limit

[Raise its limits](#operator-resources). For memory, also set `ttlAfterCompletion` on your jobs.

### Jobs Are `Running`, but Agents Don't Start

The operator has done its part. Look for what the Pods are waiting for, such as room on a node or their image:

```bash
kubectl get pods -A -l muto.io/tenant --field-selector status.phase=Pending
kubectl describe pod <pod-name> -n <tenant-namespace>
```

### Jobs Wait Without a Phase or in `Pending`

If all of them start in the end, the operator is behind: see `workqueue_depth` above. If some never do, they have a problem of their own: see [Troubleshooting](./troubleshooting.md#job-issues).

## Best Practices

1. **Measure before optimizing** - Use metrics to identify actual bottlenecks
2. **Change one variable at a time** - Makes it easier to see the impact
3. **Load test new configurations** - Verify changes improve performance
4. **Monitor continuously** - Set up dashboards and alerts
5. **Document your tuning** - Keep notes on what works for your workload

---

**See Also:**

- [Monitoring and Observability](./monitoring-observability.md) - Collecting performance data
- [Environment Variables](../configuration/environment-variables.md) - All settings of the operator
- [Architecture Overview](../architecture/overview.md) - Understanding the system design
