# Monitoring and Observability

How to monitor the Muto operator as it works today: health probes, Prometheus metrics, and logs.

!!! note "Current state"
    Muto ships controller-runtime's built-in observability plus custom `muto_*` Prometheus metrics for reconciliations and AgentJobs, configurable JSON/console logging, and OpenTelemetry tracing (off by default — set `OTEL_EXPORTER_OTLP_ENDPOINT` to enable). This page describes the operator's actual behavior.

## Overview

| Signal | Status | Where |
|---|---|---|
| Health probes | ✅ Available | `:8081/healthz`, `:8081/readyz` |
| Built-in controller-runtime metrics | ✅ Available | `:8080/metrics` |
| Logs | ✅ JSON lines by default; level and format configurable | stdout (container logs) |
| Custom `muto_*` metrics | ✅ Available | `:8080/metrics` |
| Distributed tracing (OpenTelemetry) | ✅ Available (off by default) | OTLP/HTTP export; set `OTEL_EXPORTER_OTLP_ENDPOINT` to enable |

This applies to `muto-operator`. The MCP server (`muto-mcp`) communicates over stdio and has no health or metrics endpoints, but it does export OpenTelemetry traces when configured — tracing is push-based (OTLP export), so it needs no inbound endpoint.

Both ports default to the values shown above, but the bind addresses are configurable via the `MUTO_METRICS_BIND_ADDRESS` and `MUTO_HEALTH_PROBE_BIND_ADDRESS` environment variables (see [Environment Variables](../configuration/environment-variables.md)); setting `MUTO_METRICS_BIND_ADDRESS=0` disables the metrics server entirely. The Helm chart only exposes the port *number* via `metrics.port`/`healthProbe.port` - see [Scraping](#scraping) for how `metrics.enabled` drives the bind address.

The commands on this page assume the chart was installed with `helm install muto-operator ...`, which creates the Deployment `muto-operator` in `muto-system`. Adjust the name if you used a different release name.

## Health Checks

The operator serves its probe endpoints on port **8081**:

| Endpoint | Purpose | Healthy response |
|---|---|---|
| `/healthz` | Liveness | `200 ok` |
| `/readyz` | Readiness | `200 ok` |

Both endpoints use controller-runtime's `healthz.Ping` check. They confirm that the operator process is running and serving HTTP. They do **not** check API server connectivity or informer cache sync.

The Helm chart configures the probes on the named container port `health` (`healthProbe.port`, default `8081`):

```yaml
livenessProbe:
  httpGet:
    path: /healthz
    port: health
  initialDelaySeconds: 15
  periodSeconds: 20
readinessProbe:
  httpGet:
    path: /readyz
    port: health
  initialDelaySeconds: 5
  periodSeconds: 10
```

The operator image is distroless (no shell, no `curl`), so check the endpoints with a port-forward:

```bash
kubectl port-forward -n muto-system deployment/muto-operator 8081:8081 &
curl http://localhost:8081/healthz   # ok
curl http://localhost:8081/readyz    # ok
```

### CloudFoundry

`deploy/cf/manifest.yml` runs the operator with `no-route: true` and `health-check-type: process`, so CF only checks that the process is alive. Don't switch to an `http` health check. CF sends HTTP health checks to the app port (`8080` by default), which is the operator's metrics server, and `/healthz` returns `404` there.

## Prometheus Metrics

The operator serves Prometheus metrics at `:8080/metrics` over plain HTTP without authentication. This includes both the metrics that controller-runtime and client-go register by default, and Muto's own `muto_*` families.

### Available Metrics

**Reconciliation.** The `controller` label is `tenant`, `agentjob` or `agentfleet`.

| Metric | Type | Description |
|---|---|---|
| `controller_runtime_reconcile_total` | counter | Reconciliations by `controller` and `result` (`success`, `error`, `requeue`, `requeue_after`) |
| `controller_runtime_reconcile_errors_total` | counter | Reconciliations that returned an error |
| `controller_runtime_terminal_reconcile_errors_total` | counter | Reconciliations that returned a terminal (not retried) error |
| `controller_runtime_reconcile_panics_total` | counter | Panics recovered in a reconciler |
| `controller_runtime_reconcile_timeouts_total` | counter | Reconciliations that hit the reconcile timeout |
| `controller_runtime_reconcile_time_seconds` | histogram | Reconcile duration |
| `controller_runtime_active_workers` | gauge | Workers currently reconciling |
| `controller_runtime_max_concurrent_reconciles` | gauge | Maximum number of concurrent reconciles per controller |

**Work queues.** Labels are `controller` and `name`; `workqueue_depth` also has `priority`.

| Metric | Type | Description |
|---|---|---|
| `workqueue_depth` | gauge | Objects waiting to be reconciled |
| `workqueue_adds_total` | counter | Objects added to the queue |
| `workqueue_retries_total` | counter | Objects re-queued after an error or requeue |
| `workqueue_queue_duration_seconds` | histogram | Time an object waits in the queue before it is reconciled |
| `workqueue_work_duration_seconds` | histogram | Time spent reconciling an object |
| `workqueue_unfinished_work_seconds` | gauge | Seconds of reconcile work in progress |
| `workqueue_longest_running_processor_seconds` | gauge | Duration of the longest-running reconcile |

**Kubernetes API client**

| Metric | Type | Description |
|---|---|---|
| `rest_client_requests_total` | counter | Requests to the API server by `code`, `method` and `host` |

The endpoint also exposes Go runtime (`go_*`) and process (`process_*`) metrics. The `certwatcher_*` and `controller_runtime_*webhook_panics_total` counters stay at `0` because the operator serves no webhooks.

**Job & reconciliation metrics (`muto_*`).** Registered on the same registry as the metrics above, so they appear on the same `:8080/metrics` endpoint with no extra setup.

| Metric | Type | Labels | Description |
|---|---|---|---|
| `muto_reconciliations_total` | counter | `reconciler` (`tenant`, `agentjob`, `agentfleet`), `result` (`success`, `error`) | Total reconcile calls |
| `muto_reconciliation_duration_seconds` | histogram | `reconciler` | Reconcile call duration |
| `muto_jobs_total` | counter | `tenant`, `status` (`succeeded`, `failed`) | AgentJobs that reached a terminal state |
| `muto_job_duration_seconds` | histogram | `tenant`, `status` | AgentJob duration from start to completion |
| `muto_agents_running` | gauge | `tenant` | Agent pods currently running |
| `muto_job_queue_depth` | gauge | `tenant` | AgentJobs currently in the `Running` phase (despite the name, this does not include `Pending` jobs - see Known Limitations) |

Deleting a `Running` job lowers `muto_agents_running` and `muto_job_queue_depth`. It is not counted in `muto_jobs_total` or `muto_job_duration_seconds`, because the job never succeeded or failed.

`muto_reconciliations_total{reconciler="agentjob",result="success"}` is dominated by `AgentJobReconciler`'s 5-second polling requeue while a job runs (unlike `controller_runtime_reconcile_total`, which separates `requeue_after` from `success`) - expect a high baseline rate, not an anomaly.

Labeled histograms and gauges appear only after their first observation. For example, `controller_runtime_reconcile_time_seconds` and `workqueue_depth` show up once the operator has reconciled an object.

There are no message bus metrics: the operator doesn't connect to a bus. Use those of your broker.

### Scraping

When `metrics.enabled` is `true` (the default), the Helm chart adds these annotations to the operator pod:

```yaml
prometheus.io/scrape: "true"
prometheus.io/port: "8080"
prometheus.io/path: "/metrics"
```

Prometheus setups that honor these annotations pick up the operator automatically. A typical example is `kubernetes_sd_configs` with `role: pod` plus annotation relabeling. Setting `metrics.enabled: false` disables the metrics server itself, not just its discovery. The Helm chart sets `MUTO_METRICS_BIND_ADDRESS=0` on the container, which controller-runtime treats as server disabled, and it also skips the annotations and the metrics `Service`/`ServiceMonitor`.

The chart also creates a `Service` exposing the metrics port whenever `metrics.enabled` is `true`, and an optional `ServiceMonitor` (`monitoring.coreos.com/v1`, requires the Prometheus Operator's CRDs) when `metrics.serviceMonitor.enabled` is also set - off by default, since not every cluster runs the Prometheus Operator:

```yaml
metrics:
  enabled: true
  serviceMonitor:
    enabled: true
    interval: 30s
    # Some Prometheus Operator setups only watch ServiceMonitors carrying a
    # specific label, e.g. release: kube-prometheus-stack:
    additionalLabels: {}
```

**The metrics endpoint is unauthenticated by design** (plain HTTP, no `SecureServing`), matching controller-runtime's own default. If your cluster's security posture requires restricting who can scrape it, do so at the network layer - a `NetworkPolicy` scoping access to your Prometheus namespace - rather than assuming the endpoint itself checks credentials.

Quick check:

```bash
kubectl port-forward -n muto-system deployment/muto-operator 8080:8080 &
curl -s http://localhost:8080/metrics | grep '^controller_runtime_reconcile_total'
```

Excerpt after creating a Tenant and an AgentJob:

```
controller_runtime_reconcile_total{controller="agentjob",result="requeue_after"} 6
controller_runtime_reconcile_total{controller="agentjob",result="success"} 1
controller_runtime_reconcile_total{controller="tenant",result="success"} 2
```

### OTLP Export

Prometheus scraping is pull-based and requires something in-cluster to reach the operator's `/metrics` port - not an option on every platform (e.g. CF, where there's no `ServiceMonitor` equivalent). As an alternative, the operator can push the same `muto_reconciliations_total`, `muto_reconciliation_duration_seconds`, `muto_jobs_total`, `muto_job_duration_seconds`, `muto_agents_running`, and `muto_job_queue_depth` observations over OTLP, under OTel's dotted naming convention (`muto.jobs.total`, etc.). It's off by default and independent of Prometheus scraping - enabling one doesn't disable the other.

Set `OTEL_EXPORTER_OTLP_ENDPOINT` (shared with [tracing](#distributed-tracing)) or `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT` to enable it; the same `OTEL_SERVICE_NAME`/`OTEL_RESOURCE_ATTRIBUTES` resource attributes apply. See `core/metrics.Init` in `cmd/muto-operator/main.go`.

### PromQL Queries

**Reconcile rate per controller:**
```promql
sum by (controller) (rate(controller_runtime_reconcile_total[5m]))
```

**Reconcile error ratio:**
```promql
sum by (controller) (rate(controller_runtime_reconcile_errors_total[5m]))
/
sum by (controller) (rate(controller_runtime_reconcile_total[5m]))
```

**P99 reconcile duration:**
```promql
histogram_quantile(0.99, sum by (controller, le) (rate(controller_runtime_reconcile_time_seconds_bucket[5m])))
```

**Reconcile backlog:**
```promql
sum by (controller) (workqueue_depth)
```

**P95 time objects wait in the queue:**
```promql
histogram_quantile(0.95, sum by (controller, le) (rate(workqueue_queue_duration_seconds_bucket[5m])))
```

**Failed API server requests by status code:**
```promql
sum by (code) (rate(rest_client_requests_total{code!~"2.."}[5m]))
```

## Logging

The `muto-operator` writes to **stdout** and `muto-mcp` writes to **stderr**. Each line has a level, a timestamp, a message, and key/value pairs:

JSON (default):
```json
{"level":"info","ts":1789206209.123,"logger":"muto-operator","msg":"starting muto-operator","platform":"k8s"}
{"level":"info","ts":1789206399.456,"msg":"adding tenant finalizer","controller":"tenant","controllerGroup":"muto.io","controllerKind":"Tenant","Tenant":{"name":"demo-tenant"},"namespace":"","name":"demo-tenant","reconcileID":"c0c3b48e-78e4-42f5-86ae-334acbd8aa8f","tenant":"demo-tenant","finalizer":"muto.io/tenant-cleanup"}
```

Console (`MUTO_LOG_FORMAT=console`):
```
2026-09-12T09:43:29.123Z	INFO	muto-operator	starting muto-operator	{"platform": "k8s"}
```

- Format and level are configurable via `MUTO_LOG_FORMAT` (`json`, default, or `console`) and `MUTO_LOG_LEVEL` (`debug`/`info`/`warn`/`error`, default `info`); both are matched case-insensitively. See [Environment Variables](../configuration/environment-variables.md).
- Setting `MUTO_LOG_LEVEL=debug` raises verbosity so `V(1)`-and-above messages are emitted too; `warn` or `error` narrows output instead.
- Errors have the level `error`, the message of the error in the key `error`, and a stack trace. In the JSON format it is in the key `stacktrace`; in the console format it follows on separate lines.
- Timestamps are Unix time in seconds in the JSON format, and ISO 8601 in the time zone of the container in the console format.
- Libraries can write single lines in a format of their own.

### Viewing Logs

#### Kubernetes

```bash
# Operator logs
kubectl logs -n muto-system deployment/muto-operator

# Follow logs in real time
kubectl logs -n muto-system deployment/muto-operator -f

# Logs from the last hour
kubectl logs -n muto-system deployment/muto-operator --since=1h

# Logs from before the last container restart
kubectl logs -n muto-system deployment/muto-operator --previous
```

#### CloudFoundry

The operator writes to stdout, so its lines appear as `OUT` in `cf logs`, including errors.

```bash
# Recent logs
cf logs muto-operator --recent

# Stream logs
cf logs muto-operator
```

### Filtering Logs

For the JSON format:

```bash
# Errors only
kubectl logs -n muto-system deployment/muto-operator | grep '"level":"error"'

# One reconciler
kubectl logs -n muto-system deployment/muto-operator | grep '"controller":"agentjob"'

# One object
kubectl logs -n muto-system deployment/muto-operator | grep '"name":"my-job"'

# One reconciliation
kubectl logs -n muto-system deployment/muto-operator | grep '"reconcileID":"<id>"'
```

With several replicas, `deployment/muto-operator` picks one Pod, which may not be the leader. Use `-l app.kubernetes.io/name=muto --prefix --tail=-1` instead to read all of them.

### Log Aggregation

Any collector that ships container logs works, such as Fluent Bit, Grafana Alloy, Vector, or Filebeat. Parse the lines as JSON, and keep a line that isn't JSON as plain text.

## Distributed Tracing

OpenTelemetry tracing is available, off by default. Set `OTEL_EXPORTER_OTLP_ENDPOINT` (or `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`) to enable it — traces export over OTLP/HTTP. Standard `OTEL_*` variables are honored (`OTEL_SERVICE_NAME`, `OTEL_RESOURCE_ATTRIBUTES`, `OTEL_TRACES_SAMPLER`, ...); there are no `MUTO_OTEL_*` aliases.

Spans cover reconcile loops (`TenantReconciler`, `AgentJobReconciler`, `AgentFleetReconciler`), the scheduler, both platform adapters (K8s and CF), and MCP tool invocations, and the A2A/CF HTTP clients propagate W3C `traceparent` headers.

An MCP-scheduled job produces a single trace end to end: the tool call, `Scheduler.Schedule`, and `PlatformAdapter.SpawnAgent` all share one trace ID, verified in `test/integration/k8s/tracing_test.go`. The one span that's deliberately excluded is `PlatformAdapter.WatchAgent` - its goroutine is started against a detached `context.Background()` (see the comment on `DefaultScheduler.Schedule`) so it outlives the request that spawned it, and therefore starts its own trace rather than joining the scheduling one.

A K8s `AgentJob` CR created directly (not via the MCP scheduler - see [Known Limitations](#known-limitations)) is a separate story: the reconcile loop is triggered by a watch event with no causal link to whatever created or updated the resource, so `AgentJobReconciler`'s span tree is never part of the same trace as that caller. This is standard for watch-driven controllers, not a gap specific to Muto.

## Dashboards

The chart can ship a ready-made Grafana dashboard covering the `muto_*` families (reconcile rate/duration, job throughput/duration, agents running, queue depth), as a `ConfigMap` that a Grafana sidecar discovers by label - the default behavior in kube-prometheus-stack and the Grafana Helm chart. It's off by default since not every cluster runs such a sidecar:

```yaml
metrics:
  grafanaDashboard:
    enabled: true
    additionalLabels:
      grafana_dashboard: "1"
```

The dashboard JSON lives at `deploy/helm/muto/dashboards/muto-operator.json` if you want to import it manually instead (Grafana → Dashboards → Import → paste JSON).

For resource usage, use the container metrics of the operator pod (`container_cpu_usage_seconds_total`, `container_memory_working_set_bytes`) and `kubectl top pods -n muto-system`.

## Alerting

The chart can also ship a `PrometheusRule` (`monitoring.coreos.com/v1`, requires the Prometheus Operator's CRDs, same as `serviceMonitor` above) with alerts on the `muto_*` families - off by default:

```yaml
metrics:
  prometheusRule:
    enabled: true
    additionalLabels: {}
```

It covers: a high reconcile error rate per reconciler, a high AgentJob failure rate per tenant, a sustained job-queue backlog per tenant, and a complete stop in reconcile activity. See `deploy/helm/muto/templates/prometheusrule.yaml` for the exact expressions and thresholds, and adjust them to your workload before relying on them.

!!! warning "The chart has no alert for an operator that is down"
    `MutoNoReconciliationActivity` fires only while the operator still exports metrics but no longer reconciles. When the operator is gone, its series vanish too, the expression has no result, and the alert stays silent. Add `MutoOperatorDown` and `MutoOperatorRestarting` from the rules below, with the Prometheus Operator in a `PrometheusRule` of your own.

These are plain Prometheus rules, for these two alerts and for clusters without the Prometheus Operator. Adjust the thresholds to your setup, and the `job` label in `MutoOperatorDown`: with the chart's `ServiceMonitor` it is the name of the metrics Service, `muto-operator-metrics` for the release `muto-operator`. With your own scrape configuration it is usually the `job_name` there.

```yaml
groups:
  - name: muto-operator
    rules:
      - alert: MutoOperatorDown
        expr: absent(up{job="muto-operator-metrics"} == 1)
        for: 5m
        annotations:
          summary: "Muto operator metrics endpoint is not being scraped"

      - alert: MutoReconcileErrorRateHigh
        expr: |
          sum by (controller) (rate(controller_runtime_reconcile_errors_total[5m]))
          /
          sum by (controller) (rate(controller_runtime_reconcile_total[5m]))
          > 0.1
        for: 10m
        annotations:
          summary: "More than 10% of {{ $labels.controller }} reconciliations fail"

      - alert: MutoWorkqueueBacklog
        expr: sum by (controller) (workqueue_depth) > 100
        for: 10m
        annotations:
          summary: "{{ $labels.controller }} work queue has {{ $value }} pending objects"

      - alert: MutoReconcilePanics
        expr: increase(controller_runtime_reconcile_panics_total[15m]) > 0
        annotations:
          summary: "The {{ $labels.controller }} reconciler panicked"

      # Requires kube-state-metrics
      - alert: MutoOperatorRestarting
        expr: increase(kube_pod_container_status_restarts_total{namespace="muto-system", container="muto-operator"}[30m]) > 2
        annotations:
          summary: "Muto operator restarted more than twice in 30 minutes"
```

## CI/CD Health

Pipeline health is tracked separately from the operator's runtime metrics. The [CI/CD Health dashboard](ci-health.md) shows workflow success rate, test job pass rate, Dependabot activity and review turnaround over the last 30 days. It is regenerated daily (and on every docs build) by `scripts/ci-health/collect.py`.

Failures are posted to Slack by the `CI Failure Notify` workflow (`.github/workflows/ci-failure-notify.yaml`). It reacts to failed or timed-out runs of `CI`, `E2E Tests`, `Release` and the Pages build on `main`, scheduled runs and release tags (pull-request failures are visible on the PR and are not posted), and sends one "recovered" message when a failing workflow goes green again.

To enable notifications:

1. Create a Slack incoming webhook for the target channel.
2. Add it as the `SLACK_WEBHOOK_URL` repository secret (Settings → Secrets and variables → Actions).
3. Verify the wiring: Actions → `CI Failure Notify` → Run workflow. A test message should appear in the channel.

Without the secret the workflow logs a notice and succeeds, so forks are unaffected. The workflow is only triggered by other workflows' runs once it exists on `main`.

## Known Limitations

- `metrics.enabled: false` turns off the metrics server entirely (via `MUTO_METRICS_BIND_ADDRESS=0`), not just its Service/ServiceMonitor/annotations.
- The metrics endpoint is plain HTTP without authentication. Restrict access with a NetworkPolicy.
- `/readyz` doesn't reflect API server connectivity or cache sync.
- A K8s `AgentJob` CR created directly, outside the MCP scheduler, gets its own disconnected span tree from `AgentJobReconciler` - reconcile is watch-triggered, with no causal link back to whatever created the resource. The MCP-scheduled path (tool call → scheduler → platform adapter) *is* a single trace; see [Distributed Tracing](#distributed-tracing).
- `muto_agents_running` and `muto_job_queue_depth` restart at zero with the operator. A job that started before a restart and is finished or deleted afterwards takes them below their real level, possibly below zero.
- `muto-mcp` has no observability endpoints.

---

## Best Practices

1. **Alert on sustained error ratios.** Don't page on individual reconcile errors.
2. **Watch queue depth and queue latency.** A growing `workqueue_depth` is the earliest sign of a backlog.
3. **Keep the JSON log format** if a collector parses the logs. The console format spreads errors over several lines.
4. **Restrict access to `:8080`.** The metrics endpoint is unauthenticated.

---

**See Also:**
- [Configuration: Environment Variables](../configuration/environment-variables.md)
- [Troubleshooting](./troubleshooting.md) - Common issues and diagnosis
- [Performance Tuning](./performance-tuning.md) - Optimizing Muto for your workload
