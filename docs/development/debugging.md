# Debugging Guide

Techniques for debugging, profiling, and troubleshooting Muto.

## Local Debugging

### Run Locally

Run the operator against the cluster of your current kubeconfig context, for example one from `make kind-up`:

```bash
make build
kubectl config current-context    # check that this is your test cluster
MUTO_LOG_FORMAT=console MUTO_LOG_LEVEL=debug ./bin/muto-operator
```

The operator works on **all** Tenants and jobs of that cluster. If one is already installed there, stop it first, otherwise both work on the same resources:

```bash
kubectl scale deployment/muto-operator -n muto-system --replicas=0
```

When you are done, stop your local operator and start the installed one again with `--replicas=1`, or the number it had before.

`muto-mcp` talks MCP over standard input and output, so start it from an MCP client. See [MCP Tools](../api-reference/mcp-tools.md).

### Using Delve Debugger

**Install Delve:**
```bash
go install github.com/go-delve/delve/cmd/dlv@latest
```

**Debug the operator:**
```bash
# Builds without optimizations and starts the debugger
dlv debug ./cmd/muto-operator
```

**In debugger:**
```
(dlv) break reconcilers.(*AgentJobReconciler).Reconcile    # Set breakpoint
(dlv) continue                  # Run to breakpoint
(dlv) next                      # Step to next line
(dlv) step                      # Step into function
(dlv) print req                 # Inspect variable
(dlv) locals                    # Show local variables
(dlv) quit                      # Exit
```

**Debug with VS Code:**

Create `.vscode/launch.json`:
```json
{
    "version": "0.2.0",
    "configurations": [
        {
            "name": "Muto Operator",
            "type": "go",
            "request": "launch",
            "mode": "debug",
            "program": "${workspaceFolder}/cmd/muto-operator",
            "env": {
                "MUTO_LOG_FORMAT": "console",
                "MUTO_LOG_LEVEL": "debug"
            }
        }
    ]
}
```

### Debug Tests

**Debug a test:**
```bash
# Run test under debugger
dlv test ./core/scheduler -- -test.run TestScheduleCreatesJob
```

**Debug with VS Code:**
```json
{
    "name": "Test",
    "type": "go",
    "request": "launch",
    "mode": "test",
    "program": "${fileDirname}",
    "args": ["-test.run", "TestScheduleCreatesJob"]
}
```

## Logging

### Structured Logging with go-logr

Muto logs through [go-logr](https://github.com/go-logr/logr) with a zap backend, see `core/logging`. In a reconciler, get the logger from the context. It already has the controller, namespace and name of the object:

```go
import "sigs.k8s.io/controller-runtime/pkg/log"

logger := log.FromContext(ctx)

// Log with key-value pairs
logger.Info("agents started", "tenant", job.Spec.TenantRef, "agents", len(job.Status.AgentIDs))

// Only shown with MUTO_LOG_LEVEL=debug
logger.V(1).Info("checking agent", "agentID", id)

// Log errors
logger.Error(err, "failed to start agent", "role", role)
```

Don't log an error that a reconciler returns: controller-runtime logs it.

### Log Parsing

Logs are JSON lines, unless `MUTO_LOG_FORMAT` is `console`:

```bash
# Show only errors
kubectl logs deployment/muto-operator -n muto-system | grep '"level":"error"'

# Show logs for a specific object
kubectl logs deployment/muto-operator -n muto-system | grep '"name":"my-job"'

# Show logs of one reconciler
kubectl logs deployment/muto-operator -n muto-system | grep '"controller":"agentjob"'
```

See [Monitoring and Observability](../operations/monitoring-observability.md#logging) for the format.

### Verbose Logging

Set `MUTO_LOG_LEVEL=debug` to raise verbosity so `V(1)`-and-above messages are emitted too (default `info`; also accepts `warn`/`error`).

In a test cluster, you can set it on the Deployment. This replaces the operator's Pod:

```bash
kubectl set env deployment/muto-operator -n muto-system MUTO_LOG_LEVEL=debug
```

### Temporary Debug Statements

For temporary debugging (never commit these):

```go
// In a reconciler
log.FromContext(ctx).Info("DEBUG: before transition", "phase", job.Status.Phase)

// Inspect variable in test
t.Logf("DEBUG: job = %+v", job)

// Print to stderr for quick debugging (prefer logging)
fmt.Fprintf(os.Stderr, "DEBUG: value = %v\n", value)
```

## Profiling

The binaries have no profiling flags and no pprof server. Profile the code through its tests; the flags work for one package at a time.

### CPU Profiling

Identify performance bottlenecks:

```bash
go test -cpuprofile=cpu.prof ./platform/k8s/reconcilers

# Analyze profile
go tool pprof cpu.prof
```

In the pprof interactive shell:

```
(pprof) top             # Show top functions by CPU time
(pprof) list Reconcile  # Show source code with CPU usage
(pprof) quit
```

`go tool pprof -http=: cpu.prof` shows the profile in the browser; its graphs need [Graphviz](https://graphviz.org/).

### Memory Profiling

```bash
go test -memprofile=mem.prof ./platform/k8s/reconcilers

# Memory allocated in total, or still in use at the end
go tool pprof -sample_index=alloc_space mem.prof
go tool pprof -sample_index=inuse_space mem.prof
```

`go test` also leaves the test binary, here `reconcilers.test`, in the current directory. Don't commit it.

To profile the integration suites, use `make test-profile`; see [Test Profiling](../testing/test-profiling.md).

## Tracing

OpenTelemetry tracing is available, off by default. Set `OTEL_EXPORTER_OTLP_ENDPOINT` to enable it — see [Monitoring and Observability](../operations/monitoring-observability.md#distributed-tracing) for details.

To follow a single reconciliation, filter the logs by its `reconcileID`:

```bash
kubectl logs deployment/muto-operator -n muto-system | grep '"reconcileID":"<id>"'
```

## Common Issues and Solutions

For problems with an installed Muto, such as a crashing operator or jobs that don't start, see [Troubleshooting](../operations/troubleshooting.md).

### Tests Failing with Timeout

**Increase timeout** (without the `integration` tag, no integration test runs):
```bash
go test -tags integration ./test/integration/... -timeout 40m -v
```

**Check resource availability:**
```bash
# Ensure Docker has enough memory
docker stats
```

**Run only some specs, with more output:**
```bash
go test -tags integration ./test/integration/k8s -v -timeout 30m \
  -ginkgo.focus="AgentJob" -ginkgo.show-node-events 2>&1 | tee test.log
```

### Memory or Goroutine Leaks in Operator

The metrics endpoint shows whether memory or goroutines keep growing:

```bash
curl -s http://localhost:8080/metrics \
  | grep -E '^(go_goroutines|go_memstats_heap_inuse_bytes|process_resident_memory_bytes) '
```

For an operator in the cluster, first run `kubectl port-forward -n muto-system deployment/muto-operator 8080:8080` in another terminal.

Memory that grows with the number of Tenants and jobs is no leak: the operator keeps them all in its cache.

To see what the goroutines of a locally running operator do, press `Ctrl+\` in its terminal. It prints the stack of each goroutine and **exits**.

**Check for common leaks:**

1. Goroutines not exiting (check context handling)
2. Channels not being closed
3. Maps growing unbounded (add cleanup logic)
4. Resource handles not released

## Advanced Debugging

### Trace Syscalls (Linux)

```bash
# Network and file calls of the operator and all its threads
strace -f -e trace=network,file -o operator.strace ./bin/muto-operator
```

### Race Detection

Find race conditions:

```bash
# Run tests with race detector
go test -race ./...

# Run specific test with race detector
go test -race ./core/scheduler -run TestScheduleConcurrentSameJobID
```

A report starts with `WARNING: DATA RACE` and shows the stacks of the two conflicting accesses. Protect the shared state with a lock, as `DefaultScheduler` in `core/scheduler` does with its `mu` for the `jobs` map.

## Debugging Kubernetes Integration

### Verify CRDs are installed

```bash
kubectl get crds | grep muto.io
kubectl describe crd agentjobs.muto.io
```

### Check RBAC permissions

```bash
# Verify service account permissions
kubectl auth can-i list agentjobs.muto.io --all-namespaces \
  --as=system:serviceaccount:muto-system:muto-operator

# Check bindings
kubectl get rolebindings -n muto-system
kubectl get clusterrolebindings | grep muto
```

An operator that you run locally uses your own permissions instead, so it doesn't show missing ones.

### Watch a job

```bash
# Phase changes of all jobs
kubectl get agentjobs -A --watch

# Events of the agents' Pods (the operator emits none for its resources)
kubectl get events -n <tenant-namespace> --watch

# Full job with its status
kubectl get agentjob job-123 -n <tenant-namespace> -o yaml
```

## Debugging CloudFoundry Integration

### Check CF API connectivity

```bash
# Test CF API endpoint
curl -v https://api.cf.example.com/v3/info
```

The operator gets its credentials from the variables `CF_API_URL`, `CF_USERNAME` and `CF_PASSWORD`.

### Monitor CF tasks

Agents are tasks of runner apps in the tenant's space:

```bash
cf target -o <org> -s <space>
cf apps                              # find the runner app
cf tasks <runner-app>                # list its tasks
cf task <runner-app> <task-id>       # details of one (CF CLI v8)
cf logs <runner-app> --recent        # output of all its tasks
```

## Performance Analysis

### Measure reconcile latency

With the metrics endpoint on `localhost:8080`, as [above](#memory-or-goroutine-leaks-in-operator):

```bash
curl -s http://localhost:8080/metrics \
  | grep -E '^controller_runtime_reconcile_time_seconds_(sum|count)\{controller="agentjob"\}'
```

Divide `_sum` by `_count` for the average AgentJob reconcile duration, or use the PromQL queries in [Monitoring and Observability](../operations/monitoring-observability.md#promql-queries).

### Check resource usage

```bash
# Needs the metrics-server in the cluster
kubectl top pod -n muto-system -l app.kubernetes.io/name=muto
```

---

## Next Steps

- [Setup Guide](./setup.md) - Development environment setup
- [Testing Strategy](./testing-strategy.md) - Comprehensive testing
- [Code Style](./style.md) - Coding standards

---
