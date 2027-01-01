# Frequently Asked Questions (FAQs)

Common questions about running, updating, and troubleshooting Muto.

## General Questions

### What is Muto?

Muto is a Kubernetes-native agent scheduler and orchestrator for multi-agent AI workloads. It starts agents as Pods on Kubernetes or as tasks on CloudFoundry, groups them into jobs and tenants, and reports their status and metrics.

See: [Getting Started Overview](../getting-started/overview.md)

### Is Muto production-ready?

Muto is young: there is no release yet, and its API version is `v1alpha1`, which may change incompatibly. Before you use it in production:

1. Read what [deleting a Tenant](../api-reference/crd-types.md#deletion) leaves behind, and what [A2A tenants](../api-reference/crd-types.md#a2a-tenants) have to provide
2. Pin the operator image to a commit, see [Image](../deployment/kubernetes/helm-chart.md#image)
3. Test your workload in a staging environment
4. Go through the [Production Checklist](../deployment/production-checklist.md)

### What Kubernetes versions are supported?

**Kubernetes 1.24 or later.** The integration tests run against version 1.27.

### What about CloudFoundry?

The operator uses the CloudFoundry **API v3**. The tests in CI run against [CF on kind](https://github.com/cloudfoundry/k8s-deployment) and a mock server.

### Can I run Muto without Kubernetes?

No. The agents can run on CloudFoundry only, but the operator keeps its Tenants and jobs as custom resources, so it always needs a Kubernetes API with Muto's CRDs. You create jobs with `kubectl` on both platforms.

See: [CloudFoundry Platform Architecture](../architecture/cf.md)

---

## Installation and Deployment

### How do I install Muto?

On Kubernetes, with the Helm chart from a clone of the repository. There is no published chart yet:

```bash
git clone https://github.com/muto-io/muto.git
cd muto
helm install muto-operator ./deploy/helm/muto -n muto-system --create-namespace
```

See: [Kubernetes Installation](../deployment/kubernetes/install.md), or [Deploying Muto on Cloud Foundry](https://github.com/muto-io/muto/blob/main/deploy/cf/README.md)

### Can I upgrade Muto in-place?

Yes, with `helm upgrade` from an updated clone. Running agents continue during the upgrade, and jobs that you create meanwhile are started afterwards.

Follow [Upgrade Muto](../deployment/kubernetes/install.md#upgrade-muto): it has a check to make first, and you have to pass your `values.yaml` and an image tag. With the default tag `latest`, the upgrade doesn't replace the running image.

### What about backwards compatibility?

There are no guarantees for `v1alpha1`. Before you upgrade, read the [commits](https://github.com/muto-io/muto/commits/main) since your version, and try the upgrade on a test cluster.

### Can I run multiple Muto instances?

Yes, as replicas of one operator on Kubernetes: set `replicaCount` in the Helm chart. Leader election lets one replica reconcile while the others stand by to take over.

Don't install a second release in the same cluster. Every operator watches all namespaces, so both would work on the same jobs.

---

## Configuration and Tenants

### How do I set up multi-tenancy?

Create a Tenant resource per tenant:

```yaml
apiVersion: muto.io/v1alpha1
kind: Tenant
metadata:
  name: customer-a
spec:
  namespace: customer-a
  isolationTier: shared
  messageBus:
    type: nats
```

The operator creates the namespace, and runs the tenant's jobs there. Quotas, network policies and access control are up to you.

For complete setup: [Multi-Tenant Configuration](../configuration/multi-tenant-setup.md)

### How well are tenants isolated?

Each tenant has its own namespace, and nothing more: the operator doesn't create anything else to separate them. `isolationTier` is accepted but not acted on, so `dedicated` isolates no better than `shared`. Message bus topics aren't isolated either; Muto adds no prefix and checks no names.

You can add the rest yourself, see [What You Still Have to Set Up](../configuration/multi-tenant-setup.md#what-you-still-have-to-set-up-yourself). For stronger isolation, use one cluster per tenant.

### How do I change configuration without restarting?

You can't. The operator is configured through environment variables, which can't change inside a running container. Set them under `env` in your `values.yaml`, for example the log level:

```yaml
env:
  MUTO_LOG_LEVEL: debug
```

Then [upgrade the release](../deployment/kubernetes/install.md#upgrade-muto), which replaces the operator's Pod. Running agents continue. A change made with `kubectl set env` works too, but is lost with the next upgrade.

See: [Environment Variables](../configuration/environment-variables.md)

---

## Operations and Monitoring

### How do I monitor Muto?

The operator provides:

1. **Health probes**: `/healthz` and `/readyz` on port `8081`
2. **Metrics**: controller-runtime's built-in Prometheus metrics (reconcile rate, errors, latency, work queues) plus custom `muto_*` job/reconcile metrics, at `:8080/metrics`
3. **Logs**: structured JSON lines on stdout by default, configurable via `MUTO_LOG_FORMAT`/`MUTO_LOG_LEVEL`
4. **Traces**: OpenTelemetry, off by default

```bash
# View logs
kubectl logs -n muto-system deployment/muto-operator

# View metrics (stop the port-forward with Ctrl+C)
kubectl port-forward -n muto-system deployment/muto-operator 8080:8080
curl http://localhost:8080/metrics      # in another terminal
```

The Helm chart can also install alert rules and a Grafana dashboard.

See: [Monitoring and Observability](./monitoring-observability.md)

### What SLOs should I set?

That depends on your agents: Muto adds the start of a Pod and up to 5 seconds until it notices the end of a job. You can measure these with Muto's metrics:

| SLI | Metric |
|-----|--------|
| Job success rate | `muto_jobs_total` by `status` |
| Job duration | `muto_job_duration_seconds` |
| Reconciliation errors | `muto_reconciliations_total` by `result` |
| Operator availability | `up` of the operator's scrape target |

See: [Monitoring and Observability](./monitoring-observability.md#available-metrics)

### How do I scale for high throughput?

Add nodes for more agents at the same time, and raise the operator's CPU limit if it is throttled. More operator replicas don't add throughput: only the leader reconciles, and its reconcile concurrency is fixed.

See: [Performance Tuning](./performance-tuning.md)

### What about disaster recovery?

Muto's state is in its custom resources. Export them or use Velero, and keep your Helm values. Note that restoring an `AgentJob` runs it again.

See: [Backup and Recovery](./backup-recovery.md)

---

## Troubleshooting

### Why don't my jobs start?

It depends on the phase that `kubectl get agentjobs -A` shows:

- **No phase**: The Tenant doesn't exist, or the job isn't in the Tenant's `spec.namespace`. See [Job Has No Phase](./troubleshooting.md#job-has-no-phase)
- **`Pending`**: An agent can't be created, for example because of a quota. See [Job Stays `Pending`](./troubleshooting.md#job-stays-pending)
- **`Running`**, but the agent does nothing: Its Pod may be waiting for its image or a node. See [Job Stays `Running`](./troubleshooting.md#job-stays-running)

The operator's log has the errors of the first two:

```bash
kubectl logs -n muto-system deployment/muto-operator --tail=-1 | grep '"name":"<job-name>"'
```

### How do I see job logs?

They are the logs of the job's Pods, which are deleted with the job:

```bash
# All agents of a job
kubectl logs -n <tenant-namespace> -l muto.io/job=<job-name> --prefix --tail=-1

# Follow one agent
kubectl logs -n <tenant-namespace> <job-name>-<role> --follow
```

### Can I set a timeout for a job?

Not in the `AgentJob`; it has no such field. [Limit the run time in the agent](../usage/scheduling-agent-jobs.md#timeouts).

To stop a job now, delete it. This also deletes its Pods and their logs:

```bash
kubectl delete agentjob <job-name> -n <tenant-namespace>
```

### How do I debug agent issues?

```bash
# Events, image, exit code
kubectl describe pod <pod-name> -n <tenant-namespace>

# Environment variables that Muto set
kubectl set env pod/<pod-name> -n <tenant-namespace> --list

# Shell in a running agent, if its image has one
kubectl exec -it <pod-name> -n <tenant-namespace> -- /bin/sh
```

See: [Troubleshooting Guide](./troubleshooting.md#job-fails)

---

## Performance and Optimization

### How many jobs per second can Muto handle?

There are no published benchmarks, and reconcile concurrency is fixed. Load test with your own workload; see [Load Testing](./performance-tuning.md#load-testing).

### What if the operator is using too much CPU?

Reconcile intervals and concurrency are fixed, so there is no setting that lowers CPU usage. If the operator is throttled, raise `resources.limits.cpu` in your Helm values.

See: [Operator Resources](./performance-tuning.md#operator-resources)

### Can I use Muto with a custom message bus?

Yes, any. Muto doesn't connect to a message bus: you run one, and your agents connect to it with a client library of your choice. Muto only passes them a topic name.

`messageBus.type` of a Tenant accepts `nats`, `kafka` and `a2a` only. For another bus, set it to `nats`; the value has no effect.

See: [Message Bus Setup](../configuration/message-bus-setup.md)

---

## Integration and APIs

### How do I integrate with Claude?

Muto has an MCP (Model Context Protocol) server. It talks over standard input and output, so the client starts it. For Claude Code, from a clone of the repository:

```bash
make build
claude mcp add --scope user muto -- "$PWD/bin/muto-mcp"
```

Claude can then start an agent, query its status, cancel it, and list a tenant's running agents. This works on Kubernetes only, with one agent per tenant at a time.

See: [MCP Tools](../api-reference/mcp-tools.md)

### Can I use Muto via REST API?

Muto has no REST API of its own. Its resources are part of the Kubernetes API, which is one: use it with `kubectl`, a client library, or HTTP.

### Can I schedule jobs programmatically?

Yes, with a Kubernetes client library. In Python, from a Pod whose ServiceAccount may create `agentjobs.muto.io` in the tenant's namespace:

```python
from kubernetes import client, config

config.load_incluster_config()  # outside the cluster: config.load_kube_config()
api = client.CustomObjectsApi()

job = {
    "apiVersion": "muto.io/v1alpha1",
    "kind": "AgentJob",
    "metadata": {"name": "my-job"},
    "spec": {
        "tenantRef": "customer-a",
        "trigger": {"type": "manual"},
        "agents": [{"role": "processor", "image": "registry.example.com/processor:v1"}],
    },
}

# The namespace must be the Tenant's spec.namespace
api.create_namespaced_custom_object("muto.io", "v1alpha1", "customer-a", "agentjobs", job)
```

See: [CRD Types](../api-reference/crd-types.md)

### Can I run jobs on a schedule?

Not with Muto alone. `trigger.type: cron` and `event` are accepted but not acted on: such a job starts right away, once. Create the job from a scheduler you already have, such as a Kubernetes `CronJob` or your CI system.

---

## Migration and Compatibility

### How do I migrate from another orchestrator?

1. **Install Muto** in parallel with the existing system
2. **Convert jobs** to `AgentJob` resources
3. **Test** with a subset of jobs
4. **Move the rest** step by step

An `AgentJob` can't set environment variables, arguments or volumes, so these have to move into the image. For example, this Docker Compose service:

```yaml
services:
  agent:
    image: myorg/agent:v1
    environment:
      INPUT: s3://my-bucket/input.json
```

becomes an image with the setting built in:

```dockerfile
FROM myorg/agent:v1
ENV INPUT=s3://my-bucket/input.json
```

and a job that uses it:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: my-agent
  namespace: customer-a
spec:
  tenantRef: customer-a
  trigger:
    type: manual
  agents:
    - role: processor
      image: myorg/agent-my-input:v1
```

Don't build credentials into images. See [What a Job Can't Set](../usage/scheduling-agent-jobs.md#what-a-job-cant-set).

### Is there a data migration tool?

No.

### Can I run Muto alongside my existing scheduler?

Yes. The operator only acts on Muto's own resources and the Pods it created for them.

---

## Support and Community

### Where can I get help?

In the documentation, and with [GitHub Issues](https://github.com/muto-io/muto/issues) for bugs and questions.

### How do I report a bug?

Collect the information listed in [Getting Help](./troubleshooting.md#getting-help), remove confidential data, and open an issue with:

- Expected vs. actual behavior
- Steps to reproduce
- Logs and diagnostics
- Environment (Kubernetes version, operator image)

### How do I contribute?

See: [Contributing Guide](../development/contributing.md)

### What versions are supported?

There is no release yet, so there are no supported version ranges. Fixes go to the `main` branch. Each commit there is published as an image tagged `sha-<short commit>`.

---

**See Also:**

- [Troubleshooting Guide](./troubleshooting.md) - Detailed solutions
- [Monitoring](./monitoring-observability.md) - Observability setup
- [Performance Tuning](./performance-tuning.md) - Optimization
- [Backup and Recovery](./backup-recovery.md) - Disaster recovery
