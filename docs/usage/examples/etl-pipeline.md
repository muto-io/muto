# Example: ETL with Error Recovery

Process a day of data in parts, so that a failure costs one part instead of the whole run. Each part is its own `AgentJob`, and a script submits the missing ones and repeats those that fail.

For ordered stages (extract, validate, transform, aggregate), see the [data pipeline](./multi-agent-workflow.md). This example uses its `acme-corp` tenant.

The script needs a recent `kubectl`, such as 1.31, to wait for a field without giving a value.

## The Agent

Agents get no arguments from the job, so the agent reads its date and part from the job name, `etl-<date>-<part>`:

```sh
#!/bin/sh
set -eu

part="${MUTO_JOB_ID##*-}"
rest="${MUTO_JOB_ID%-*}"
day="${rest##*-}"
out="s3://company-data/etl/$day/part-$part.parquet"

# Write to a temporary name, so that a half-written file never looks finished
timeout 30m /app/etl --day "$day" --part "$part" --output "$out.tmp"
aws s3 mv "$out.tmp" "$out"
```

## The Job

Save this as `etl.yaml`:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: etl-DAY-PART
  namespace: acme-corp
  labels:
    app: etl
    day: "DAY"
spec:
  tenantRef: acme-corp
  trigger:
    type: manual
  agents:
    - role: loader
      image: registry.example.com/etl:v1.0.0
  ttlAfterCompletion: 86400
```

## The Script

Save this as `run-etl.sh`. It runs all parts in parallel and gives each up to three tries:

```bash
#!/usr/bin/env bash
set -euo pipefail

day=${1:?usage: run-etl.sh YYYYMMDD}
parts=4
tries=3

run_part() {
  local part=$1 job="etl-$day-$1" try phase
  # A job that failed in an earlier run must not use up a try.
  phase=$(kubectl get agentjob "$job" -n acme-corp -o jsonpath='{.status.phase}' 2> /dev/null || true)
  [ "$phase" != Failed ] || kubectl delete agentjob "$job" -n acme-corp > /dev/null
  for ((try = 1; try <= tries; try++)); do
    if ! kubectl get agentjob "$job" -n acme-corp > /dev/null 2>&1; then
      sed "s/DAY/$day/g; s/PART/$part/g" etl.yaml | kubectl create -f - > /dev/null
    fi
    kubectl wait "agentjob/$job" -n acme-corp \
      --for=jsonpath='{.status.completedAt}' --timeout=1h > /dev/null || return 1
    phase=$(kubectl get agentjob "$job" -n acme-corp -o jsonpath='{.status.phase}')
    [ "$phase" = Succeeded ] && return 0
    echo "$job failed, try $try of $tries" >&2
    kubectl logs -n acme-corp -l "muto.io/job=$job" --tail=20 >&2 || true
    [ "$try" -lt "$tries" ] || return 1
    kubectl delete agentjob "$job" -n acme-corp > /dev/null
  done
}

pids=()
for ((part = 0; part < parts; part++)); do
  run_part "$part" &
  pids+=($!)
done

failed=0
for pid in "${pids[@]}"; do
  wait "$pid" || failed=$((failed + 1))
done

echo "failed parts: $failed"
[ "$failed" -eq 0 ]
```

```bash
bash run-etl.sh 20261227
```

Run it again after a failure: parts that succeeded are skipped, and failed parts get three new tries. That works until `ttlAfterCompletion` deletes the jobs, after which every part runs again and overwrites its output.

## See Also

- [Error Handling and Recovery](./error-handling.md)
- [Scheduling Agent Jobs](../scheduling-agent-jobs.md)
