# Example: Distributed Search Indexing

Build a search index with several agents that each handle one shard, and tune how fast it runs. This example uses the `acme-corp` tenant of the [data pipeline](./multi-agent-workflow.md). The indexer program, the bucket and the search service are your own.

## The Agent

Agents of one role start together, and each Pod name ends in its index:

```sh
#!/bin/sh
set -eu

shards=8    # same as maxReplicas in index.yaml
shard="${HOSTNAME##*-}"
run="${MUTO_JOB_ID##*-}"

exec timeout 1h /app/index \
  --shard "$shard" --of "$shards" \
  --input "s3://company-data/documents/" \
  --index "products-$run"
```

Indexing into a new index per run means a failed run changes nothing that users see.

## The Job

Save this as `index.yaml`:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: index-RUN_ID
  namespace: acme-corp
spec:
  tenantRef: acme-corp
  trigger:
    type: manual
  agents:
    - role: indexer
      image: registry.example.com/indexer:v1.0.0
      maxReplicas: 8
  ttlAfterCompletion: 86400
```

## Run and Publish

Switch searches to the new index only when all shards succeeded. The script needs a recent `kubectl`, such as 1.31:

```bash
#!/usr/bin/env bash
set -euo pipefail

run=$(date +%Y%m%d%H%M%S)
sed "s/RUN_ID/$run/g" index.yaml | kubectl create -f -
kubectl wait "agentjob/index-$run" -n acme-corp \
  --for=jsonpath='{.status.completedAt}' --timeout=2h
phase=$(kubectl get agentjob "index-$run" -n acme-corp -o jsonpath='{.status.phase}')

if [ "$phase" != Succeeded ]; then
  echo "run $run: $phase" >&2
  exit 1
fi
./switch-alias.sh "products-$run"    # your search service's alias switch
```

## Tuning

Measure before changing anything:

```bash
# How long each agent took: a slow one points to an uneven shard
kubectl get pods -n acme-corp -l muto.io/job=index-RUN_ID -o json | jq '
  .items[] | .status.containerStatuses[0].state.terminated as $t | select($t)
  | {name: .metadata.name, seconds: (($t.finishedAt | fromdate) - ($t.startedAt | fromdate))}'

# CPU and memory while running (needs metrics-server)
kubectl top pods -n acme-corp -l muto.io/job=index-RUN_ID
```

| Symptom | Change |
|---|---|
| CPU at the limit | Raise the limit in the namespace's `LimitRange` |
| CPU low, the job is slow | The search service or storage is the limit: fewer agents or bigger batches |
| Agents stay `Pending` | Not enough room: fewer agents or more nodes |
| One shard much slower | Split by document count or size instead of by key |

Change `maxReplicas` and `shards` together. All agents start at once, and Muto doesn't adjust their number while a job runs. See [Performance Tuning](../../operations/performance-tuning.md).
