# Reconciler Configuration

How Muto's Kubernetes reconcilers actually behave today, and what is and isn't tunable.

## Overview

Muto has three reconcilers, each a standard controller-runtime controller registered in `cmd/muto-operator/main.go`: `TenantReconciler`, `AgentJobReconciler`, and `AgentFleetReconciler`. None of them expose worker-count, sync-period, backoff, retry-limit, or job-timeout settings - the operator's manager (`newManager` in `cmd/muto-operator/main.go`) only configures the metrics and health-probe bind addresses and leader election; everything else is controller-runtime's own default behavior (1 concurrent reconcile per controller, controller-runtime's built-in rate-limiting requeue, no periodic full resync beyond the informer cache's default resync).

If you're trying to tune reconciliation performance today, there's nothing to set. This page describes what each reconciler actually does.

## TenantReconciler

Watches `Tenant` resources (`ctrl.NewControllerManagedBy(mgr).For(&v1alpha1.Tenant{})`) and creates the tenant's namespace. Its code for A2A gateways [doesn't work at present](./multi-tenant-setup.md#a2a-gateway), and for the same reason [a deleted Tenant needs its finalizer removed by hand](./multi-tenant-setup.md#what-the-reconciler-does-on-delete). No configurable timeout or retry limit; errors are returned to controller-runtime, which requeues with its default rate-limiting backoff.

## AgentJobReconciler

Watches `AgentJob` resources (`.For(&v1alpha1.AgentJob{})`) and delegates agent spawn/status/terminate calls to a `scheduler.PlatformAdapter` instead of managing Pods directly. Its reconcile loop uses a few fixed, hardcoded requeue intervals - not configurable via any env var:

| Situation | Behavior |
|---|---|
| Agent IDs are tracked but not all have reached a terminal phase (or none are tracked yet) | Requeue after `5s` |
| CloudFoundry is still staging a role's image | Requeue after `5s`; the job stays `Pending` |
| All agents finished (job reached `Succeeded`/`Failed`) | Requeue after `job.Spec.TTLAfterCompletion` seconds; no requeue if that is `0` |
| Job is in a terminal phase and its TTL has elapsed | Transition to `Terminating` (no further requeue needed from this path) |

An `AgentJob` must be in its Tenant's `spec.namespace`; otherwise no agents are spawned. A retry of an unfinished spawn reuses the agents already started: tracked IDs first, then the Pod or CloudFoundry task with the same name. A job that was already `Running` when the operator was upgraded has no tracked IDs, so the reconciler first adopts the Pods that the job owns.

`AgentJob.spec.ttlAfterCompletion` (seconds, optional) is the only lifecycle timing field on the CRD today - it controls cleanup delay after completion, not a maximum job runtime. There is no `timeout` or `retryPolicy` field on `AgentJob`; a job that never reaches a terminal pod phase is requeued every 5s indefinitely.

## AgentFleetReconciler

Watches `AgentFleet` resources (`.For(&v1alpha1.AgentFleet{})`) and counts the fleet's jobs in its status. It isn't triggered by changes to those jobs, so the counts can be out of date. No configurable timing; same controller-runtime default requeue/backoff as the others on error.

## EventWatcher

`platform/k8s/eventwatcher.go` defines an `EventWatcher` type that subscribes to a message-bus topic for a tenant and invokes a handler per message. It is **not currently instantiated anywhere in `cmd/muto-operator` or `cmd/muto-mcp`** - it exists in the codebase but isn't wired into either binary, so messages on a bus trigger nothing in Muto. It has no worker pool, queue, or Kubernetes-event-watching behavior (despite the name, it watches message-bus messages). Changes to Muto's own resources are handled by the reconcilers' controller-runtime watches via `For` above; Pods aren't watched but polled.

## Monitoring Reconciler Health

These are controller-runtime's own built-in Prometheus metrics (not Muto-specific), automatically exposed on the operator's `/metrics` endpoint - see [Environment Variables](./environment-variables.md) for `MUTO_METRICS_BIND_ADDRESS`.

```promql
# Reconciliation queue depth
workqueue_depth

# Reconciliation latency (95th percentile)
histogram_quantile(0.95, sum by (controller, le) (rate(controller_runtime_reconcile_time_seconds_bucket[5m])))

# Failed reconciliations
controller_runtime_reconcile_errors_total

# Retry attempts
workqueue_retries_total
```

Example alerting rules:

```yaml
groups:
  - name: muto-reconcilers
    interval: 30s
    rules:
      - alert: ReconciliationQueueBacklog
        expr: sum by (controller) (workqueue_depth) > 100
        for: 5m
        annotations:
          summary: "Reconciliation queue is backing up"

      - alert: HighReconciliationErrors
        expr: sum by (controller) (rate(controller_runtime_reconcile_errors_total[5m])) > 0.1
        for: 5m
        annotations:
          summary: "High reconciliation error rate"

      - alert: SlowReconciliation
        expr: histogram_quantile(0.95, sum by (controller, le) (rate(controller_runtime_reconcile_time_seconds_bucket[5m]))) > 10
        for: 5m
        annotations:
          summary: "Reconciliation is slow (>10s p95)"
```

### Troubleshooting Checklist

```bash
# Check operator logs
kubectl logs -n muto-system deployment/muto-operator -f

# Check reconciler metrics (the image has no shell or curl, so port-forward)
kubectl port-forward -n muto-system deployment/muto-operator 8080:8080 &
curl -s localhost:8080/metrics | grep -E '^(controller_runtime_reconcile|workqueue_depth)'

# Show a job's status
kubectl describe agentjob <job-name> -n <namespace>

# Events of the agents' Pods (the operator emits none for its resources)
kubectl get events -n <namespace> --sort-by='.lastTimestamp'
```

## If You Need Reconciler Tuning

There's currently no supported way to change worker concurrency, requeue backoff, or add a job-level timeout/retry policy. If your workload needs this, it's a code change (e.g. `controller.Options{MaxConcurrentReconciles: ...}` passed to `ctrl.NewControllerManagedBy(mgr).WithOptions(...)`, or a new field on `AgentJob.Spec`), not a configuration one - open an issue rather than looking for an env var.

## See Also

- [Environment Variables](./environment-variables.md) - Core and platform configuration variables
- [Architecture: Reconcilers](../architecture/reconcilers.md) - How reconcilers work
- [Deployment: Production Checklist](../deployment/production-checklist.md) - Pre-launch verification
