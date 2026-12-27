# Muto API Documentation

| API | Purpose |
|-----|---------|
| **[CRD API](#crd-api)** | Define tenants, agent jobs and fleets as Kubernetes resources |
| **[Agent environment](#agent-environment)** | What Muto passes to the agents it starts |
| **[MCP Tools](#mcp-tools)** | Start and monitor agents from Claude and other MCP clients |

Muto has no HTTP API of its own: the CRDs are served by the Kubernetes API server, and the MCP server talks over stdio. It [sends no webhooks](../api-reference/webhook-api.md).

---

## CRD API

Three kinds in `muto.io/v1alpha1`:

- **Tenant** (cluster-scoped) names a tenant and the namespace its jobs run in.
- **AgentJob** (namespaced) runs one or more agents to completion, in its Tenant's namespace.
- **AgentFleet** (namespaced) counts the state of a list of jobs.

```yaml
apiVersion: muto.io/v1alpha1
kind: Tenant
metadata:
  name: my-tenant
spec:
  namespace: agents-my-tenant
  isolationTier: shared
  messageBus:
    type: nats
---
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: my-job
  namespace: agents-my-tenant
spec:
  tenantRef: my-tenant
  trigger:
    type: manual
  agents:
    - role: coordinator
      image: registry.example.com/coordinator:v1.0.0
```

The operator creates the Tenant's namespace, so apply the Tenant first and wait until it is ready:

```bash
kubectl apply -f tenant.yaml
kubectl wait --for=jsonpath='{.status.ready}'=true tenant/my-tenant
kubectl apply -f agentjob.yaml

kubectl get agentjobs -n agents-my-tenant
kubectl explain agentjob.spec.agents
```

Some descriptions that `kubectl explain` prints are out of date: they promise a message bus of its own for the `dedicated` tier, RBAC for each Tenant, tenant-prefixed topics and `cron`/`event` triggers, none of which exists. Go by the CRD Type Reference.

[:octicons-book-24: **CRD Type Reference**](../api-reference/crd-types.md) - every field, and what the operator does with it

[:octicons-file-24: **openapi.yaml**](./openapi.yaml) - the same schemas as OpenAPI 3.0 components

`v1alpha1` may change incompatibly.

---

## Agent Environment

On Kubernetes, each agent Pod gets its tenant, role, job name and message bus topic as [environment variables](../configuration/environment-variables.md#injected-into-agent-containers). On Cloud Foundry, apps that Muto pushes get only the tenant and role.

Muto runs no message broker, publishes no messages and defines no message format. Agents that need to talk to each other connect to a broker you run. See the [Message API Reference](../api-reference/message-api.md) and [Message Bus Setup](../configuration/message-bus-setup.md).

---

## MCP Tools

`muto-mcp` lets Claude and other MCP clients start, check and cancel agents. It creates Pods directly, on Kubernetes only: it doesn't create `AgentJob` resources, and it only knows the jobs started since it was launched.

### Available Tools

| Tool | Arguments | Purpose |
|---|---|---|
| `schedule_agent_job` | `job_id`, `tenant_id`, `image`, `trigger_source`, `ttl` | Start an agent |
| `get_job_status` | `job_id` | Phase of a job |
| `cancel_job` | `job_id` | Delete a job's Pod |
| `list_active_agents` | `tenant_id` | Jobs of a tenant that haven't finished |
| `describe_tenant` | `tenant_id` | Number of those jobs |

All arguments are required, but `trigger_source` and `ttl` are not acted on. Arguments of `schedule_agent_job`, for example:

```json
{
  "job_id": "my-job",
  "tenant_id": "my-tenant",
  "image": "registry.example.com/worker:v1.0.0",
  "trigger_source": "manual",
  "ttl": 0
}
```

A tenant can have one agent at a time this way: the next job fails until the Pod of the previous one is deleted. See [Limitations](../api-reference/mcp-tools.md#limitations).

### MCP Server Setup

The server uses your current Kubernetes context and starts agents in the namespace `MUTO_NAMESPACE` (default `default`). Build it from a clone of the repository and register it with Claude Code:

```bash
make build
claude mcp add --scope user muto -- "$PWD/bin/muto-mcp"
```

[:octicons-book-24: **MCP Tools Reference**](../api-reference/mcp-tools.md)

---

## Next Steps

- [Quick Start](../getting-started/quick-start.md)
- [Scheduling Agent Jobs](../usage/scheduling-agent-jobs.md)
- [Troubleshooting](../operations/troubleshooting.md)
- [GitHub Issues](https://github.com/muto-io/muto/issues)
