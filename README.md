# Muto

**Muto** is a Kubernetes-native agent scheduler and orchestrator for multi-agent AI workloads.

> The name comes from the Godzilla universe: M.U.T.O. (Massive Unidentified Terrestrial Organism) - a creature that consumes energy and adapts. Fitting for a scheduler that consumes workloads and adapts to multi-tenant demand.

---

## Architecture

```
┌─────────────────────────────────────────────────────────────────┐
│  cmd/                        Entry points                        │
│    muto-operator             Kubernetes controller manager       │
│    muto-mcp                  MCP server for Claude integration   │
├─────────────────────────────────────────────────────────────────┤
│  platform/                   Infrastructure adapters             │
│    k8s/                      Kubernetes PlatformAdapter +        │
│      reconcilers/            TenantReconciler, AgentJobReconciler│
│                              AgentFleetReconciler                │
│    cf/                       Cloud Foundry PlatformAdapter       │
├─────────────────────────────────────────────────────────────────┤
│  core/                       Domain logic (platform-agnostic)    │
│    agent/                    Job, Spec and Phase types           │
│    scheduler/                DefaultScheduler, FSM transitions   │
│    tenant/                   Tenant validation, topic prefixing  │
│    messaging/                MessageBus interface + registry     │
│      nats/                   NATS implementation                 │
│      kafka/                  Kafka implementation                │
├─────────────────────────────────────────────────────────────────┤
│  mcp/                        Model Context Protocol layer        │
│    server/                   MCP server wiring (mcp-go)         │
│    tools/                    ScheduleAgentJob, GetJobStatus,     │
│                              CancelJob, ListActiveAgents,        │
│                              DescribeTenant handlers             │
└─────────────────────────────────────────────────────────────────┘
```

Data flow:
- **Operator on Kubernetes**: `AgentJob -> platform/k8s/reconcilers -> platform/k8s -> Pods`
- **Operator with Cloud Foundry**: `AgentJob -> platform/k8s/reconcilers -> platform/cf -> CF Tasks`
- **MCP server** (Kubernetes only): `Claude -> mcp/tools -> core/scheduler -> platform/k8s -> Pods`

---

## Quick Start

### Prerequisites

- [Go 1.27+](https://golang.org/dl/)
- [kind](https://kind.sigs.k8s.io/) (Kubernetes in Docker)
- [kubectl](https://kubernetes.io/docs/tasks/tools/)
- [Docker](https://www.docker.com/)

### 1. Spin up a local cluster

```bash
make kind-up
```

This creates a `muto-dev` kind cluster and installs the CRDs.

### 2. Run the operator

```bash
# Build binaries
make build

# Run the operator against your current kubeconfig context
./bin/muto-operator
```

### 3. Use the MCP server

The MCP server lets Claude (or any MCP-compatible client) start and manage agents. It talks over standard input and output, so the client starts it. For Claude Code:

```bash
claude mcp add --scope user muto -- "$PWD/bin/muto-mcp"
```

For Claude Desktop, open **Settings > Developer > Edit Config** and add the server to `claude_desktop_config.json`:

```json
{
  "mcpServers": {
    "muto": {
      "command": "/path/to/bin/muto-mcp"
    }
  }
}
```

Claude can then call the tools `schedule_agent_job`, `get_job_status`, `cancel_job`, `list_active_agents` and `describe_tenant`.

The server starts Pods directly instead of creating `AgentJob`s, one agent per tenant at a time. See the [MCP Tools Reference](docs/api-reference/mcp-tools.md) for this and other limitations.

### Tear down

```bash
make kind-down
```

---

## Cloud Foundry Deployment

Muto can also run as a long-lived Cloud Foundry app. See [Cloud Foundry Deployment Guide](deploy/cf/README.md) for step-by-step instructions.

### Key differences from Kubernetes

| Feature | Kubernetes | Cloud Foundry |
|---------|------------|---------------|
| Agents | Pods | CF tasks |
| State | Muto resources in the Kubernetes API | The same: Tenants and AgentJobs are Kubernetes resources here too |
| Buildpack | N/A | Binary buildpack |
| Network access to the operator | A Service for metrics | None (`no-route: true`) |
| Health checks | Kubelet probes | CF process health checks |
| Operator replicas | Several, with leader election | A single instance |

### Quick start on CF

The operator also needs a Kubernetes cluster on CF, because Tenants and AgentJobs
are Kubernetes objects. First follow
[Cluster access](deploy/cf/README.md#cluster-access) to create `muto-kubeconfig`.

```bash
# Build Linux binary
GOOS=linux GOARCH=amd64 make build

# Push without starting
cp deploy/cf/.profile bin/
cf push -f deploy/cf/manifest.yml -p bin/ --no-start

# Never commit these
cf set-env muto-operator KUBECONFIG_B64 "$(base64 < muto-kubeconfig | tr -d '\n')"
cf set-env muto-operator CF_API_URL https://api.cf.example.com
cf set-env muto-operator CF_USERNAME admin
cf set-env muto-operator CF_PASSWORD your-password
cf start muto-operator
rm muto-kubeconfig
```

See `deploy/cf/README.md` for full configuration reference.

---

## Testing

Muto includes an e2e test suite for each platform:

### Kubernetes E2E Tests
- **Lifecycle**: Agent job creation, running, completion
- **Multi-Agent**: Jobs with coordinator and worker roles; no messages are exchanged
- **Failure Scenarios**: Pod deletion, startup failures, long startup times, restart loops
- **Stress Testing**: High-volume jobs, rapid churn, namespace limits
- **Integration**: CRDs and reconcilers, A2A gateway, MCP roundtrip, tenant isolation, TTL cleanup

### CloudFoundry E2E Tests
- **Setup**: Real Cloud Foundry (CF on kind in CI) or a mock server
- **Lifecycle**: Task creation, execution, completion on CF
- **Multi-Agent**: Tasks for several roles on CF
- **Failure Scenarios**: Task timeouts, crashes, invalid commands, OOM handling
- **Tenant Isolation**: Tasks of different tenants run in separate spaces
- **Stress Testing**: Concurrent task creation, rapid submit/cancel
- **Cleanup**: Resource cleanup and TTL verification

### Quick Start

```bash
# Run all K8s e2e tests (K3s cluster spun up automatically)
make test-integration-k8s

# Run all CF e2e tests (mock server unless CF_E2E_API_URL is set)
make test-integration-cf

# Run both K8s and CF e2e tests
make test-e2e

# Run all integration tests (backward compatible)
make test-integration

# Run unit tests with coverage
make test-unit
```

### Test Organization

Tests are organized by platform for clarity and independent execution:

```
test/integration/
├── k8s/              # Kubernetes e2e tests and their helpers
├── cf/               # CloudFoundry e2e tests and their helpers
└── README.md         # Testing guide
```

See [test/integration/README.md](test/integration/README.md) for:
- Detailed test descriptions
- Contributing guide for new tests
- GitHub Actions CI/CD setup
- Debugging and troubleshooting tips

## CRDs

All CRDs live in `deploy/crds/` and are in the `muto.io` API group (`v1alpha1`).

### Tenant

Cluster-scoped resource that names a tenant and the namespace its jobs run in. The operator creates that namespace if it doesn't exist.

```yaml
apiVersion: muto.io/v1alpha1
kind: Tenant
metadata:
  name: my-team
spec:
  isolationTier: shared      # shared | dedicated
  namespace: my-team-ns
  messageBus:
    type: nats               # nats | kafka | a2a
```

`isolationTier` is required but not acted on: `dedicated` gives a tenant no isolation that `shared` doesn't. For `messageBus`, see [Message Bus](#message-bus).

### AgentJob

Namespaced resource that describes a single agent workload run.

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: summarise-pr-42
  namespace: my-team-ns
spec:
  tenantRef: my-team
  agents:
    - role: worker
      image: ghcr.io/my-org/agent:latest
      maxReplicas: 3         # how many agents to start
  trigger:
    type: manual
  messageBus:
    topic: tenant.my-team.summarise-pr-42
  ttlAfterCompletion: 300
```

The job starts once, as soon as it is created. `trigger.type` also accepts `cron` and `event`, but they are not acted on. The job must be in its Tenant's `spec.namespace`.

Status phases: `Pending -> Running -> Succeeded | Failed`, then `Terminating` if `ttlAfterCompletion` is set

### AgentFleet

Namespaced resource that groups multiple AgentJobs under a single tenant and tracks aggregate progress.

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentFleet
metadata:
  name: nightly-batch
  namespace: my-team-ns
spec:
  tenantRef: my-team
  jobRefs:
    - summarise-pr-42
    - review-pr-43
```

The fleet reconciler counts `runningJobs`, `completedJobs`, and `totalJobs` in its status. It recounts when the fleet itself changes, not when one of its jobs does, so the counts can be out of date.

---

## Message Bus

Muto doesn't run a message bus or connect to one. If your agents exchange messages, you run a broker such as NATS or Kafka, and your agents connect to it. On Kubernetes, the operator passes them the job's `spec.messageBus.topic` in `MUTO_MESSAGEBUS_TOPIC`.

The Tenant's `spec.messageBus.type` is required, but `nats` and `kafka` are not acted on. `a2a` has [requirements of its own](docs/api-reference/crd-types.md#a2a-tenants).

Agents written in Go can use the NATS and Kafka clients in `core/messaging`. See [Message Bus Setup](docs/configuration/message-bus-setup.md).

---

## Multi-Tenancy

Muto runs each tenant's jobs in a place of their own:

- **Kubernetes**: the Tenant's `spec.namespace`. The operator starts no agents for a job outside of it.
- **Cloud Foundry**: a space or an org named after the tenant, which you create. The operator's `CF_ISOLATION_TIER` decides which, for all tenants.

It enforces nothing else. Network policies, quotas, access control and a separate message bus are up to you: see [Multi-Tenant Setup](docs/configuration/multi-tenant-setup.md#what-you-still-have-to-set-up-yourself).

Start topic names with `tenant.<tenant>.` so that tenants don't collide on a shared bus. This is a convention: Muto passes the topic on unchanged and doesn't check it.

---

## API Reference

Full OpenAPI 3.0 schemas for all CRDs are in [`docs/api/openapi.yaml`](docs/api/openapi.yaml).

Every field also has inline documentation accessible via `kubectl explain`:

```bash
kubectl explain agentjob.spec
kubectl explain agentjob.spec.agents
kubectl explain tenant.spec.isolationTier
kubectl explain agentfleet.spec.jobRefs
```

Some of these descriptions are out of date. They say that `isolationTier: dedicated` gives a tenant its own message bus, that a ready Tenant has RBAC, that job topics are prefixed with the tenant, and that `cron` and `event` triggers act. None of this happens. Go by the [CRD Type Reference](docs/api-reference/crd-types.md).

---

## Project Layout

```
cmd/            Binary entry points
core/           Domain logic (no Kubernetes imports)
mcp/            MCP server and tool handlers
platform/       Infrastructure adapters (Kubernetes, CF)
deploy/         CRD manifests, Helm chart, CF manifest, kind config, RBAC
test/           Integration, Helm chart and documentation tests
skills/         Claude skill definitions
```

---

## License

Apache License 2.0

Muto is licensed under the Apache License 2.0, which provides:
- Explicit patent grant and protection
- Clear rights for commercial and private use
- Compatibility with Kubernetes ecosystem standards
- Full protection for derivative works

See [LICENSE](LICENSE) for full license text and [NOTICE](NOTICE) for third-party component licenses.
