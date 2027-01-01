# Example: Calling External Systems

Agents are ordinary containers, so they reach webhooks, APIs, databases and caches the way any program does. Muto has no integration of its own and passes no settings or secrets: build addresses into the image, and read credentials at run time.

## Credentials

Agents run as the namespace's `default` ServiceAccount, but get no Kubernetes API token, so they can't read Kubernetes Secrets. On AWS, GCP or Azure, use the cloud's workload identity for that ServiceAccount, and read credentials from the cloud's secret manager, as in the [data pipeline](./multi-agent-workflow.md#give-the-agents-access).

## Webhook When the Work Is Done

Save this as the image's `entrypoint.sh`. It needs `curl`:

```sh
#!/bin/sh
set -u

timeout 30m /app/work
status=$?

# A lost notification must not fail finished work.
curl -sS --max-time 10 --retry 3 -X POST "${WEBHOOK_URL:-}" \
  -H 'Content-Type: application/json' \
  -d "{\"job\":\"${MUTO_JOB_ID:-}\",\"role\":\"${MUTO_ROLE:-}\",\"exitCode\":$status}" ||
  echo "webhook failed" >&2

exit "$status"
```

Each agent sends its own. For one notification per job, send it from the script that submits the job.

## External API

Always set a timeout, and send a key that makes a repeated request harmless if the API supports it:

```go
package main

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

func main() {
	client := &http.Client{Timeout: 15 * time.Second}

	req, err := http.NewRequest(http.MethodPost, os.Getenv("API_URL"), strings.NewReader(`{"amount":10}`))
	if err != nil {
		log.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	// The Pod name differs per replica, and stays the same if the job is
	// deleted and created again under its name.
	req.Header.Set("Idempotency-Key", os.Getenv("MUTO_TENANT")+"/"+os.Getenv("HOSTNAME"))

	resp, err := client.Do(req)
	if err != nil {
		log.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		log.Fatal(err)
	}
	if resp.StatusCode >= 300 {
		log.Fatal(fmt.Errorf("%s: %s", resp.Status, body))
	}
}
```

A job resubmitted under a new name gets a new key. If that can happen, use an ID from your data instead, such as an order number.

For retries, see [Error Handling](./error-handling.md#retry-with-backoff).

## Database

Use an upsert, so that running the job again gives the same result. With PostgreSQL:

```sql
INSERT INTO results (batch, item, value)
VALUES ($1, $2, $3)
ON CONFLICT (batch, item) DO UPDATE SET value = EXCLUDED.value;
```

Take `batch` and `item` from your data, such as a date and a record ID, not from the job name: a resubmitted job may have a new one.

Each agent opens its own connections, so keep the pool small: many agents times a large pool can exhaust the server.

## Cache

A cache saves work that agents would repeat. Treat it as optional, so that the job still works when it is down. With Redis:

```sh
#!/bin/sh
set -eu

key="result:$(sha256sum /data/input | cut -d' ' -f1)"

# -e makes error replies fail instead of being printed as the value (Redis 7)
if value=$(redis-cli -e -u "$REDIS_URL" --raw GET "$key") && [ -n "$value" ]; then
  printf '%s\n' "$value"
  exit 0
fi

value=$(/app/compute /data/input)
redis-cli -e -u "$REDIS_URL" SET "$key" "$value" EX 86400 >/dev/null || echo "cache write failed" >&2
printf '%s\n' "$value"
```

## Network Access

If you restrict egress with a NetworkPolicy, allow DNS and each system the agents call.
