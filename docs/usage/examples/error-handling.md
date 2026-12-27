# Example: Error Handling and Recovery

Muto starts each agent once. It doesn't restart failed agents and jobs have no timeout, so both belong in your code. This page shows how.

## Retry with Backoff

Retry only what can succeed on a second try:

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"time"
)

// errPermanent marks failures that a retry can't fix, such as bad input.
var errPermanent = errors.New("permanent")

func retry(ctx context.Context, attempts int, op func(context.Context) error) error {
	delay := time.Second
	for i := 1; ; i++ {
		err := op(ctx)
		if err == nil || errors.Is(err, errPermanent) || i == attempts {
			return err
		}
		log.Printf("attempt %d/%d: %v", i, attempts, err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay + rand.N(delay)): // jitter spreads out agents that failed together
		}
		delay *= 2
	}
}

func main() {
	// The agent's own deadline: jobs have none.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	err := retry(ctx, 5, func(context.Context) error {
		return fmt.Errorf("replace this with your work")
	})
	if err != nil {
		log.Fatal(err) // a non-zero exit marks the agent as failed
	}
}
```

For a program you can't change, use `timeout 30m /app/run` in the image's entrypoint.

## Circuit Breaker

Muto has no circuit breaker. An agent that calls a failing service many times can stop early itself:

```go
package main

import (
	"errors"
	"log"
)

var errOpen = errors.New("circuit open")

// breaker stops calling after max failures in a row. An agent is short-lived,
// so it never closes again: the job fails and you submit it later.
type breaker struct{ failures, max int }

func (b *breaker) call(op func() error) error {
	if b.failures >= b.max {
		return errOpen
	}
	if err := op(); err != nil {
		b.failures++
		return err
	}
	b.failures = 0
	return nil
}

func main() {
	b := &breaker{max: 3}
	for _, item := range []string{"a", "b", "c", "d", "e"} {
		err := b.call(func() error { return errors.New("service down") })
		if errors.Is(err, errOpen) {
			log.Fatal(err)
		}
		log.Printf("%s: %v", item, err)
	}
}
```

The state belongs to one agent. To share it between agents or jobs, keep it in a store they can all reach, or use a proxy or service mesh that has circuit breaking.

## Graceful Degradation

Decide per dependency whether the agent can go on without it:

```go
package main

import (
	"errors"
	"log"
)

func enrich(record string) (string, error) { return "", errors.New("enrichment service down") }

func process(record string) string {
	extra, err := enrich(record)
	if err != nil {
		// Optional step: keep the record and mark it for a later run.
		log.Printf("not enriched: %v", err)
		return record + " enriched=false"
	}
	return record + " " + extra
}

func main() {
	log.Println(process("order-1"))
}
```

For a required dependency, exit with a non-zero code instead of writing partial results.

## Recovering a Failed Job

- **By hand:** delete the job and create it again. See [Retries](../scheduling-agent-jobs.md#retries).
- **In a script:** skip stages that succeeded and repeat the failed one, as in the [data pipeline](./multi-agent-workflow.md#4-repeating-a-failed-stage).
- **Automatically:** a reconciler can [resubmit failed jobs](./custom-reconciler.md#pattern-2-resubmit-failed-jobs) once.

All three run the work again, so make it safe to repeat: write to a temporary name and rename, or use upserts.

## See What Failed

```bash
# Phase and result per agent
kubectl get agentjob my-job -n my-tenant -o jsonpath='{.status.phase} {.status.agentResults}{"\n"}'

# Logs of all its agents
kubectl logs -n my-tenant -l muto.io/job=my-job --prefix --tail=-1
```

The logs are gone once the job and its Pods are deleted.
