# Example: Message Bus Patterns

Agents exchange messages over a bus that you run. Muto passes `messageBus.topic` to each agent as `MUTO_MESSAGEBUS_TOPIC`, and does nothing else with it. A job can't pass other settings, so put the bus address in the agent image, for example `ENV NATS_URL=nats://nats.nats.svc:4222`.

See [Message Bus Setup](../../configuration/message-bus-setup.md) to install one.

## Publish and Subscribe

Muto's Go package is enough for this. With NATS it needs a JetStream stream that covers the subject:

```bash
nats stream add EVENTS --subjects 'tenant.acme.>' --defaults
```

```go
package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/muto-io/muto/core/messaging"
	_ "github.com/muto-io/muto/core/messaging/nats" // registers "nats"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	bus, err := messaging.NewBus(messaging.BusTypeNATS, &messaging.Config{
		URLs: []string{os.Getenv("NATS_URL")},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer bus.Close()

	topic := os.Getenv("MUTO_MESSAGEBUS_TOPIC")
	got := make(chan []byte, 1)
	err = bus.Subscribe(ctx, topic, func(_ string, data []byte) error {
		select {
		case got <- data:
		default:
		}
		return nil // nil acknowledges; an error asks for redelivery
	})
	if err != nil {
		log.Fatal(err)
	}

	if err := bus.Publish(ctx, topic, []byte("ready")); err != nil {
		log.Fatal(err)
	}

	select {
	case data := <-got:
		log.Printf("received %q", data)
	case <-ctx.Done():
		log.Fatal("no message")
	}
}
```

What the package does:

- **NATS:** every subscriber gets every message the stream still holds, so one that starts late misses nothing. A handler error redelivers the message, with no limit.
- **Kafka:** `Subscribe` reads partition 0 only, from the newest message, without consumer groups. Errors from the handler are ignored. Use a Kafka client library if you need more.

The order in which agents start is not fixed. With Kafka, a message sent before the reader subscribes is lost to it.

## Request and Reply

The package has no request-reply, so use the NATS client. Use a subject that no stream covers:

```go
package main

import (
	"log"
	"os"
	"time"

	"github.com/nats-io/nats.go"
)

func main() {
	nc, err := nats.Connect(os.Getenv("NATS_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer nc.Close()
	subject := "rpc.acme.price"

	// The responder. Agents with the same queue group share the requests.
	_, err = nc.QueueSubscribe(subject, "pricers", func(m *nats.Msg) {
		if err := m.Respond([]byte("42")); err != nil {
			log.Print(err)
		}
	})
	if err != nil {
		log.Fatal(err)
	}

	// The requester, normally another agent.
	reply, err := nc.Request(subject, []byte("item-7"), 5*time.Second)
	if err != nil {
		log.Fatal(err) // includes "no responders" if none is listening yet
	}
	log.Printf("price: %s", reply.Data)
}
```

## Replaying Events

A JetStream stream keeps the history, so a new job can rebuild state from all earlier events. Subscribing with `DeliverAll` (the default of the Muto package) replays them in order. Set the stream's limits to how long you need the history.

```bash
nats stream view EVENTS
```

## Dead-Letter Queue

Muto has none. With the NATS client, move a message aside after a few failed deliveries. Add `dlq.acme` to a stream of its own first:

```bash
nats stream add DLQ --subjects 'dlq.acme' --defaults
```

```go
package main

import (
	"errors"
	"log"
	"os"
	"time"

	"github.com/nats-io/nats.go"
)

const maxDeliveries = 3

func handle([]byte) error { return errors.New("cannot process") }

func main() {
	nc, err := nats.Connect(os.Getenv("NATS_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		log.Fatal(err)
	}

	_, err = js.Subscribe(os.Getenv("MUTO_MESSAGEBUS_TOPIC"), func(m *nats.Msg) {
		if handle(m.Data) == nil {
			_ = m.Ack()
			return
		}
		meta, err := m.Metadata()
		if err != nil || meta.NumDelivered < maxDeliveries {
			_ = m.NakWithDelay(5 * time.Second)
			return
		}
		// Acknowledge only once the message is safe in the dead-letter stream.
		if _, err := js.Publish("dlq.acme", m.Data); err != nil {
			_ = m.NakWithDelay(5 * time.Second)
			return
		}
		_ = m.Ack()
	}, nats.ManualAck())
	if err != nil {
		log.Fatal(err)
	}
	time.Sleep(time.Minute)
}
```

With Kafka, publish the failed record to a topic such as `tenant.acme.orders.dlq` from your consumer, then commit the offset.

## Topics and Tenants

Muto doesn't keep tenants apart on the bus. [Enforce it on the bus](../../configuration/multi-tenant-setup.md#message-bus-topic-isolation).
