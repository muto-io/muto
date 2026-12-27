# Messaging: Inter-Agent Communication

Agents can coordinate by exchanging messages over a bus such as NATS or Kafka. You run the bus, and your agents connect to it. Muto's part is small: on Kubernetes, it passes each agent the topic name from its job.

Muto itself publishes no messages, subscribes to none and connects to no bus.

## Messaging Architecture

```
┌──────────────────┐
│ AgentJob         │
│ messageBus.topic │
└────────┬─────────┘
         │ read by
         ▼
┌──────────────────┐
│ Muto operator    │
└────────┬─────────┘
         │ sets MUTO_MESSAGEBUS_TOPIC
         ▼
┌──────────────────┐    publish     ┌─────────────┐   subscribe   ┌──────────────────┐
│ Agent A          ├───────────────►│ Your bus    ├──────────────►│ Agent B          │
│ (your image)     │                │ NATS, Kafka │               │ (your image)     │
└──────────────────┘                └─────────────┘               └──────────────────┘
```

The address and credentials of the bus aren't part of a job. Your agents need them from elsewhere, for example the address from their image and the credentials from a Secret they read at run time.

Agents on CloudFoundry, and agents started through the MCP server, don't get the topic. See [What Agents Receive](../api-reference/message-api.md#what-agents-receive).

## MessageBus Interface

`core/messaging` has a Go interface with a NATS and a Kafka backend. The operator and the MCP server don't use it, but an agent written in Go can:

- **Publish** - Send bytes to a topic
- **Subscribe** - Call a handler with the topic and bytes of each message
- **Close** - End the subscriptions and the connection

A message is only its topic and its bytes: the packages add no ID, timestamp, tenant or headers. Agents in other languages, or with other needs, use any client library for their bus.

[Message Bus Setup](../configuration/message-bus-setup.md#using-mutos-go-packages-in-an-agent) has an example and the limits of each backend.

## Topic Naming Convention

Topics start with the tenant, with dots as separators:

```
tenant.tenant-a.data-pipeline.extracted
├─ tenant.tenant-a: Tenant
├─ data-pipeline: Topic of the job
└─ extracted: Added by the agent for a specific event
```

Write the topic with its prefix in the job:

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
    - role: extractor
      image: registry.example.com/extractor:v1.0.0
    - role: transformer
      image: registry.example.com/transformer:v1.0.0
  messageBus:
    topic: tenant.tenant-a.data-pipeline
```

**Isolation:** The prefix is a convention, not a boundary. Muto adds no prefix, doesn't check the topic, and doesn't see the messages. A job can name another tenant's topic, and any agent that can log in to the bus can use every topic that its credentials allow. If tenants must not read each other's messages, give each its own NATS account or server, or its own Kafka user with prefixed ACLs. Subject permissions alone don't isolate JetStream tenants within one NATS account; see [Message Bus Topic Isolation](../configuration/multi-tenant-setup.md#message-bus-topic-isolation).

## Message Format

The format is up to your agents. For example:

```json
{
  "jobId": "data-pipeline",
  "event": "extracted",
  "outputLocation": "s3://bucket/data-pipeline/extracted.json",
  "recordsProcessed": 1500
}
```

Keep messages small, and send references to large data instead of the data itself.

## Choosing a Bus

The `messageBus.type` of a Tenant accepts `nats` and `kafka`, but nothing acts on either value, so it doesn't limit your choice.

| | NATS with JetStream | Kafka |
|---|---|---|
| Operation | Few moving parts, easy to operate | More infrastructure to manage |
| Resources | Low | Higher CPU and memory use |
| Storage | Messages are kept in a stream | Messages are kept in the topic |
| Replay of old messages | Yes | Yes, by offset |
| Tenant isolation | An account or server per tenant; subject permissions alone aren't enough | ACLs by topic prefix, for example `tenant.tenant-a.` with the final dot |
| Suits | Coordination between agents | High volumes, or an existing Kafka |

Use JetStream rather than plain NATS: all agents of a job start together, and plain NATS drops messages that are published before the receiver has subscribed. With Kafka, read the topic from the beginning for the same reason. Muto's Go package for Kafka can't do that, because it reads only new messages from partition 0.

### Other Buses

Agents can use any bus that their images support, such as RabbitMQ or a cloud provider's queue. Muto needs no setting or plugin for it.

### A2A

A Tenant with `messageBus.type: a2a` is different: its agents get the address of a gateway and a token instead of connecting to a broker. You have to provide both. See [A2A tenants](../api-reference/crd-types.md#a2a-tenants).

## Message Lifecycle

```
Agent A publishes a message
    │
    ▼
The bus checks Agent A's credentials (if you set them up)
    │
    ├─ Stores the message (JetStream, Kafka)
    │
    ▼
Agent B receives it, now or when it subscribes
    │
    ├─ Processes the message
    ├─ Acknowledges it
    │
    ▼
Agent B exits when it has nothing left to do
```

What happens when an agent fails depends on the bus and on the agent:

- **Delivery**: Expect a message more than once, for example when an agent fails before it acknowledges. Make the processing repeatable
- **Ordering**: Kafka keeps the order within a partition, and JetStream within a stream. Redeliveries can break it
- **Failed senders**: Muto doesn't tell the other agents when one fails. Put a time limit on waiting, or the job stays `Running` forever
- **Dead letters**: Muto has no dead-letter queue. Use the features of your bus

## Monitoring Message Bus Health

Muto has no message bus metrics. Use the monitoring built into your bus: the NATS server monitoring endpoint (`:8222/varz`, `/connz`) or Kafka consumer-group lag.

---

## Next Steps

- **[Message Bus Setup](../configuration/message-bus-setup.md)** - Run a bus and connect agents to it
- **[Message-Driven Coordination](../usage/multi-agent-patterns.md#pattern-5-message-driven-coordination)** - A working example
- **[Security Model](./security-model.md)** - What separates tenants, and what doesn't
- **[Concepts (Message Bus)](../getting-started/concepts.md#message-bus)** - Return to concepts
