# Message API Reference

Muto publishes no messages, subscribes to none and defines no message format. It doesn't run a broker either. What it does is pass each agent a topic name and a few other values, which your agents can use to talk to each other over a broker you run.

To react to the state of a job, watch the `AgentJob` instead: see [Monitoring Job Progress](../usage/scheduling-agent-jobs.md#monitoring-job-progress).

---

## What Agents Receive

The operator sets these environment variables in each agent Pod on Kubernetes:

| Variable | Value | Set |
|---|---|---|
| `MUTO_TENANT` | `spec.tenantRef` of the job | always |
| `MUTO_ROLE` | the agent's `role` | always |
| `MUTO_JOB_ID` | name of the `AgentJob` | always |
| `MUTO_MESSAGEBUS_TOPIC` | `spec.messageBus.topic` of the job, unchanged | always; empty if the job has no topic |
| `MUTO_A2A_GATEWAY` | `http://a2a-gateway.<namespace>.svc.cluster.local:8080` | if the Tenant's `messageBus.type` is `a2a` |
| `MUTO_A2A_TOKEN` | key `token` of the Secret `muto-a2a-token` in the job's namespace | if the Tenant's `messageBus.type` is `a2a` |

For what an `a2a` Tenant needs, see [A2A tenants](./crd-types.md#a2a-tenants).

Not every agent gets all of them:

- **Cloud Foundry**: apps that Muto pushes get only `MUTO_TENANT` and `MUTO_ROLE`.
- **MCP server**: agents started with [`schedule_agent_job`](./mcp-tools.md#schedule_agent_job) get only `MUTO_TENANT` and `MUTO_ROLE`.

There is no variable for the type of the bus, its address or credentials. Your agents need those from elsewhere, for example from their image.

---

## Topic Names

The convention is `tenant.<tenant>.<name>`, with dots as separators:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: data-pipeline
  namespace: tenant-a
spec:
  tenantRef: tenant-a
  trigger:
    type: manual
  agents:
    - role: producer
      image: registry.example.com/producer:v1.0.0
    - role: consumer
      image: registry.example.com/consumer:v1.0.0
  messageBus:
    topic: tenant.tenant-a.data-pipeline
```

Write the whole name, including the prefix. The operator adds no prefix and doesn't check the name, so a job can name another tenant's topic. If tenants must not read each other's messages, set that up in the broker: an account or server per tenant on NATS, or prefixed ACLs on Kafka. Permissions on `tenant.<tenant>.>` alone don't isolate tenants that use JetStream in one NATS account; see [Message Bus Topic Isolation](../configuration/multi-tenant-setup.md#message-bus-topic-isolation).

All agents of the job get the same topic. An agent that needs more than one can derive them from it, for example `$MUTO_MESSAGEBUS_TOPIC.results`.

On NATS a topic is a subject, where `*` matches one part of the name and a final `>` matches all the remaining ones. Kafka topics have no such wildcards.

---

## Messages Between Agents

The content of the messages is up to you. For a working producer and consumer, see [Message-Driven Coordination](../usage/multi-agent-patterns.md#pattern-5-message-driven-coordination). Keep in mind:

- All agents of a job start together. A consumer may subscribe after the first message was sent, so use a broker feature that stores messages, such as NATS JetStream or a Kafka topic read from the beginning.
- An agent that waits for messages keeps its job `Running` until it exits. Let it stop by itself, by a last message or a timeout.
- Brokers can deliver a message more than once. Make the processing repeatable.
- Send references to large data, not the data itself.

---

## Related Documentation

- [Message Bus Setup](../configuration/message-bus-setup.md) - running a broker, and Muto's Go packages for NATS and Kafka
- [Multi-Agent Patterns](../usage/multi-agent-patterns.md) - ways to coordinate agents, with and without messages
- [CRD Types](./crd-types.md) - every field of `AgentJob` and `Tenant`
