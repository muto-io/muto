# Performance Tuning and Scaling

Optimize Muto for your workload: message bus, resource allocation, and scaling.

## Overview

Muto's performance depends on several factors:

- **Message bus capacity** - Throughput and latency of inter-agent communication
- **Resource allocation** - CPU, memory, and disk available to operator and agents
- **Cluster capacity** - Number of nodes and their resources

This guide covers tuning each layer.

## Reconciler Tuning

The reconcilers have nothing to tune: worker count, requeue intervals, retries and backoff are fixed. See [Reconciler Configuration](../configuration/reconciler-config.md) for how they behave.

## Message Bus Tuning

The message bus handles inter-agent communication.

### NATS Configuration

For development and small deployments:

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: nats-config
data:
  nats.conf: |
    # Server settings
    max_connections: 100000
    max_control_line: 4096
    max_payload: 1MB
    
    # Performance tuning
    lame_duck_duration: 30s
    ping_interval: 2m
    ping_max_outstanding: 2
    
    # Clustering (optional)
    cluster {
      listen: 0.0.0.0:6222
      authorization {
        user: internal
        password: internal
      }
    }
    
    # JetStream (persistent messaging)
    jetstream {
      store_dir: /data
      max_memory_store: 1GB
      max_file_store: 10GB
    }
```

### Kafka Configuration

For enterprise and high-throughput:

```yaml
apiVersion: kafka.strimzi.io/v1beta2
kind: Kafka
metadata:
  name: muto-kafka
spec:
  kafka:
    version: 3.4.0
    replicas: 3
    resources:
      requests:
        memory: "1Gi"
        cpu: "500m"
      limits:
        memory: "2Gi"
        cpu: "1000m"
    config:
      # Performance tuning
      num.network.threads: 4
      num.io.threads: 4
      socket.send.buffer.bytes: 102400
      socket.receive.buffer.bytes: 102400
      socket.request.max.bytes: 104857600
      
      # Replication
      default.replication.factor: 3
      min.insync.replicas: 2
      
      # Retention
      log.retention.hours: 168
      log.segment.bytes: 1073741824
```

### Topic Configuration

Configure topics for optimal throughput:

```bash
# High-throughput topic (many partitions)
kafka-topics.sh --create \
  --topic muto-workflow \
  --partitions 10 \
  --replication-factor 3 \
  --config min.insync.replicas=2 \
  --config compression.type=snappy

# Low-latency topic (few partitions, low retention)
kafka-topics.sh --create \
  --topic muto-events \
  --partitions 3 \
  --replication-factor 3 \
  --config retention.ms=3600000
```

## Resource Allocation

### Operator Pod Resources

Set CPU and memory requests/limits appropriately:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: muto-operator
  namespace: muto-system
spec:
  template:
    spec:
      containers:
      - name: operator
        resources:
          requests:
            # These values are guaranteed
            cpu: 500m
            memory: 512Mi
          limits:
            # Max the pod can use
            cpu: 2000m
            memory: 2Gi
```

**Sizing guidelines:**

| Workload | CPU Request | Memory Request | CPU Limit | Memory Limit |
|----------|-------------|-----------------|-----------|--------------|
| Small (< 100 jobs/min) | 200m | 256Mi | 1000m | 1Gi |
| Medium (100-500 jobs/min) | 500m | 512Mi | 2000m | 2Gi |
| Large (500-2000 jobs/min) | 1000m | 1Gi | 4000m | 4Gi |
| XL (> 2000 jobs/min) | 2000m | 2Gi | 8000m | 8Gi |

### Agent Pod Resources

`AgentJob` has no resource fields, and Muto sets no requests or limits on agent pods. To set defaults or limits, apply a Kubernetes `LimitRange` to the tenant's namespace.

## Horizontal Scaling

### Operator Replicas

Run a single operator replica (`replicaCount: 1`, the chart default). The operator has no leader election, so additional replicas would reconcile the same resources at the same time.

### Node Scaling

Add more nodes when operator CPU is > 80%:

```bash
# Check current usage
kubectl top nodes
kubectl top pods -n muto-system

# Scale cluster (e.g., GKE)
gcloud container clusters resize muto-cluster --num-nodes 10

# Or use cluster autoscaling
kubectl edit deployment muto-autoscaler
```

## Benchmarking and Performance Testing

### Load Testing

Generate synthetic job load to test capacity:

```bash
#!/bin/bash
# load-test.sh - Simple load test

NUM_JOBS=1000
START_TIME=$(date +%s)

for i in $(seq 1 $NUM_JOBS); do
  kubectl apply -f - <<EOF
apiVersion: muto.io/v1
kind: AgentJob
metadata:
  name: load-test-$i
  namespace: default
spec:
  tenant: default
  agents:
  - name: test-agent
    image: alpine:latest
    command: ["sh", "-c"]
    args: ["echo 'Job $i'; sleep 5"]
  timeout: 60s
EOF
done

# Wait for all jobs to complete
sleep 30
while [ $(kubectl get agentjob -o json | jq '.items | length') -gt 0 ]; do
  echo "Waiting for jobs to complete..."
  sleep 10
done

END_TIME=$(date +%s)
DURATION=$((END_TIME - START_TIME))
THROUGHPUT=$((NUM_JOBS * 60 / DURATION))

echo "Completed $NUM_JOBS jobs in $DURATION seconds"
echo "Throughput: $THROUGHPUT jobs/minute"
```

### Metrics to Monitor

During load testing, monitor these metrics. Muto has job-level `muto_*` metrics, so combine those with controller-runtime's reconcile metrics and container metrics:

```promql
# AgentJob reconciliations per second
sum(rate(controller_runtime_reconcile_total{controller="agentjob"}[1m]))

# P95 AgentJob reconcile latency
histogram_quantile(0.95, sum by (le) (rate(controller_runtime_reconcile_time_seconds_bucket{controller="agentjob"}[1m])))

# Reconcile backlog
sum by (controller) (workqueue_depth)

# Reconciliation errors per second
sum by (controller) (rate(controller_runtime_reconcile_errors_total[1m]))

# Operator CPU usage
rate(container_cpu_usage_seconds_total{namespace="muto-system", container="muto-operator"}[1m])

# Operator memory usage
container_memory_working_set_bytes{namespace="muto-system", container="muto-operator"}
```

## Optimization Checklist

Use this checklist to optimize your Muto deployment:

- [ ] **Operator Resources**: Match resource requests to workload size (see sizing table)
- [ ] **Message Bus**: Use Kafka for high-throughput, NATS for simple
- [ ] **Monitoring**: Enable metrics and set up dashboards
- [ ] **Alerting**: Set alerts for error rates and latency
- [ ] **Load Testing**: Validate capacity before production

## Common Optimization Scenarios

### Scenario 1: High Operator CPU or Memory Usage

**Problem:** The operator is consistently close to its CPU or memory limit

**Solution:**
```bash
# Raise the operator's requests and limits
kubectl edit deployment/muto-operator -n muto-system
# Change spec.template.spec.containers[0].resources
```

### Scenario 2: Job Execution Bottleneck

**Problem:** Jobs complete but agents are waiting for message bus

**Solution:**
```bash
# For Kafka, increase broker throughput
kubectl edit statefulset kafka -n kafka
# Increase: num.network.threads, num.io.threads

# Scale message bus (add replicas)
kubectl scale statefulset nats -n message-bus --replicas=3
```

### Scenario 3: Backlog of Pending Jobs

**Problem:** Jobs are created but not scheduled

**Solution:**
```bash
# Check if jobs are valid
kubectl get agentjobs -o wide | grep Pending

# Look for reconcile errors
kubectl logs -n muto-system deployment/muto-operator | grep -i error
```

---

## Best Practices

1. **Measure before optimizing** - Use metrics to identify actual bottlenecks
2. **Change one variable at a time** - Makes it easier to see the impact
3. **Load test new configurations** - Verify changes improve performance
4. **Monitor continuously** - Set up dashboards and alerts
5. **Plan for growth** - Capacity plan for 2-3x your current load
6. **Document your tuning** - Keep notes on what works for your workload

---

**See Also:**
- [Monitoring and Observability](./monitoring-observability.md) - Collecting performance data
- [Configuration Reference](../configuration/environment-variables.md) - All tunable parameters
- [Architecture Overview](../architecture/overview.md) - Understanding the system design
