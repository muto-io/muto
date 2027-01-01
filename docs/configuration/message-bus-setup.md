# Message Bus Setup and Configuration

Muto doesn't run a message bus or connect to one. If your agents need to exchange messages, you run a broker and your agents connect to it. Muto's part is to pass them a topic name.

## Overview

On Kubernetes, the operator sets `MUTO_TENANT`, `MUTO_ROLE`, `MUTO_JOB_ID` and `MUTO_MESSAGEBUS_TOPIC` in each agent's container. On Cloud Foundry, apps that Muto pushes get only `MUTO_TENANT` and `MUTO_ROLE`, and so do agents started through the [MCP server](../api-reference/mcp-tools.md). See [What Agents Receive](../api-reference/message-api.md#what-agents-receive).

There is no Muto setting for the type, address or credentials of a broker. Your agents need these from elsewhere, for example from their image: an `AgentJob` can't set environment variables or mount Secrets.

## Running NATS or Kafka

Install the broker as you would without Muto, for example with its official Helm chart. Nothing in Muto has to be told about it. For NATS with JetStream:

```bash
helm repo add nats https://nats-io.github.io/k8s/helm/charts/
helm install nats nats/nats --namespace messaging --create-namespace \
  --set config.jetstream.enabled=true
```

Agents in any namespace then reach it at `nats://nats.messaging:4222`. This installation has no authentication: before several tenants share it, set up an account for each. Subject permissions alone don't isolate them; see [Message Bus Topic Isolation](./multi-tenant-setup.md#message-bus-topic-isolation).

## Topic Naming

Name topics `tenant.<tenant>.<name>` in `spec.messageBus.topic` of the `AgentJob`. This is a convention: the operator passes the name on unchanged, adds no prefix and doesn't check it. See [Topic Names](../api-reference/message-api.md#topic-names).

`core/tenant` has two Go functions for the convention: `TopicPrefix(tenantID)` returns `tenant.<tenantID>.`, and `ValidateTopic(tenantID, topic)` returns an error if a topic lacks that prefix. Nothing calls `ValidateTopic` for you.

## `messageBus.type` of a Tenant

The field accepts `nats`, `kafka` or `a2a`. `nats` and `kafka` are accepted but not acted on; choose either one. `a2a` gives agent Pods two more variables, and has requirements of its own: see [A2A tenants](../api-reference/crd-types.md#a2a-tenants).

## Using Muto's Go Packages in an Agent

`core/messaging` has a small `MessageBus` interface (`Publish`, `Subscribe`, `Close`) with a NATS and a Kafka backend. The operator and the MCP server don't use them, but an agent written in Go can:

```go
package main

import (
	"context"
	"log"
	"os"

	"github.com/muto-io/muto/core/messaging"
	_ "github.com/muto-io/muto/core/messaging/nats" // registers "nats"
)

func main() {
	bus, err := messaging.NewBus(messaging.BusTypeNATS, &messaging.Config{
		URLs: []string{"nats://nats.messaging:4222"},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer bus.Close()

	topic := os.Getenv("MUTO_MESSAGEBUS_TOPIC")
	if err := bus.Publish(context.Background(), topic, []byte("done")); err != nil {
		log.Fatal(err)
	}
}
```

For Kafka, import `core/messaging/kafka`, use `messaging.BusTypeKafka`, and give the brokers as `host:port`.

`messaging.Config` has the fields `URLs`, `Username`, `Password`, `TLS` and `AllowInsecureAuth`, and nothing else: no settings for reconnects, partitions or replication. If you need more, use a NATS or Kafka client library directly.

Set `TLS` to a `*tls.Config` to encrypt the connection, such as `&tls.Config{MinVersion: tls.VersionTLS12}` for a broker with a publicly trusted certificate. NATS also uses TLS for `tls://` URLs. A `Username` without TLS is an error, because the password would travel unencrypted; set `AllowInsecureAuth` if the network already protects it.

- **NATS**: uses JetStream, but doesn't create a stream. Create one that covers your topic first, otherwise `Publish` and `Subscribe` fail. The chart above installs a Pod with the [NATS CLI](https://github.com/nats-io/natscli) for this:

    ```bash
    kubectl exec -n messaging deployment/nats-box -- \
      nats --server nats://nats.messaging:4222 \
      stream add my-job --subjects tenant.tenant-a.my-job --defaults
    ```

- **Kafka**: `Subscribe` reads only partition 0, and only messages sent after it started. Use topics with one partition, and make sure the consumer is ready before the producer sends. There are no consumer groups. With `Username` set, it logs in with SASL `PLAIN`.

## See Also

- [Message API](../api-reference/message-api.md) - topic names and the variables agents receive
- [Message-Driven Coordination](../usage/multi-agent-patterns.md#pattern-5-message-driven-coordination) - an example with a producer and a consumer
- [Multi-Tenant Setup](./multi-tenant-setup.md) - what a Tenant sets up and what it doesn't
