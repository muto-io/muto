# Example: Multi-Agent Data Pipeline

A realistic example of a complex data processing workflow with multiple coordinated agents.

## Scenario

Build a data pipeline that:
1. **Extracts** data from a database
2. **Validates** the extracted data
3. **Transforms** it into a standard format (parallel processing)
4. **Aggregates** the results and publishes them to storage

This is a common pattern for ETL (Extract, Transform, Load) operations.

## Architecture

All agents of an `AgentJob` start together, and Muto doesn't order them. The stages depend on each other, so each one is a job of its own, and a script submits the next job when the previous one has succeeded. Agents don't share a filesystem, so they exchange data through object storage.

```
run-pipeline.sh            Agents                    s3://company-data/runs/<run>/

Job extract ──────► ┌─────────────────┐
                    │    extractor    │ ──────────► extracted.json
                    └─────────────────┘
Job validate ─────► ┌─────────────────┐
                    │    validator    │ ──────────► validated.json
                    └─────────────────┘
Job transform ────► ┌───────────────┐ ┌───────────────┐
                    │ transformer-0 │ │ transformer-1 │
                    └───────────────┘ └───────────────┘
                            │                 └────► transformed-1.json
                            └──────────────────────► transformed-0.json
Job aggregate ────► ┌─────────────────┐
                    │   aggregator    │ ──────────► output.parquet
                    └─────────────────┘
```

The programs `/app/extract`, `/app/validate`, `/app/transform` and `/app/aggregate`, the image name and the bucket are placeholders for your own. Everything else is complete.

## Step 1: Prepare the Tenant

You need a cluster with a running Muto operator, see the [Installation Guide](../../deployment/kubernetes/install.md). On your machine you need `kubectl` (a recent version, such as 1.31), Docker, `jq`, and the AWS CLI (`aws`) with access to the bucket.

### Create the Tenant

Save this as `tenant.yaml`:

```yaml
apiVersion: muto.io/v1alpha1
kind: Tenant
metadata:
  name: acme-corp
spec:
  namespace: acme-corp
  isolationTier: shared
  messageBus:
    type: nats      # required, but this example uses no message bus
```

The operator creates the namespace:

```bash
kubectl apply -f tenant.yaml
kubectl wait tenant/acme-corp --for=jsonpath='{.status.ready}'=true --timeout=60s
```

### Allow the Agents to Read the Database Password

A job can't pass secrets to its agents. They run as the namespace's `default` ServiceAccount, so allow that to read one Secret:

```bash
kubectl create secret generic db-credentials -n acme-corp \
  --from-literal=username=analytics_user \
  --from-literal=password=secure-password

kubectl create role read-db-credentials -n acme-corp \
  --verb=get --resource=secrets --resource-name=db-credentials
kubectl create rolebinding read-db-credentials -n acme-corp \
  --role=read-db-credentials --serviceaccount=acme-corp:default
```

The agents also need access to the bucket. Use the identity integration of your cloud for the same ServiceAccount, such as IAM roles for service accounts on EKS.

### Set Default Resources

Requests and limits apply to all agents in the namespace. Save this as `limits.yaml`, and create it with `kubectl apply -f limits.yaml`:

```yaml
apiVersion: v1
kind: LimitRange
metadata:
  name: agent-defaults
  namespace: acme-corp
spec:
  limits:
    - type: Container
      defaultRequest:
        cpu: "1"
        memory: "2Gi"
      default:
        cpu: "4"
        memory: "2Gi"
```

## Step 2: Build the Agent Image

A job can't set arguments or environment variables either. One image serves all stages: its entrypoint looks at the variables that Muto sets. Save this as `entrypoint.sh`:

```sh
#!/bin/sh
set -eu

# The job is named <stage>-<run>, so all jobs of a run find the same data
run="${MUTO_JOB_ID##*-}"
data="s3://company-data/runs/$run"

case "$MUTO_ROLE" in
  extractor)
    # Read the database credentials through the Kubernetes API
    sa=/var/run/secrets/kubernetes.io/serviceaccount
    secret=$(curl -sSf --cacert "$sa/ca.crt" \
      -H "Authorization: Bearer $(cat "$sa/token")" \
      "https://kubernetes.default.svc/api/v1/namespaces/$(cat "$sa/namespace")/secrets/db-credentials")
    DB_USER=$(printf '%s' "$secret" | jq -r '.data.username | @base64d')
    DB_PASSWORD=$(printf '%s' "$secret" | jq -r '.data.password | @base64d')
    export DB_USER DB_PASSWORD
    exec timeout 30m /app/extract --output "$data/extracted.json"
    ;;
  validator)
    exec timeout 15m /app/validate \
      --input "$data/extracted.json" --output "$data/validated.json"
    ;;
  transformer)
    # The Pod name ends in the agent's index: 0 or 1
    index="${HOSTNAME##*-}"
    exec timeout 45m /app/transform --part "$index" --parts 2 \
      --input "$data/validated.json" --output "$data/transformed-$index.json"
    ;;
  aggregator)
    exec timeout 20m /app/aggregate \
      --input "$data/transformed-0.json" --input "$data/transformed-1.json" \
      --output "$data/output.parquet"
    ;;
  *)
    echo "unknown role: $MUTO_ROLE" >&2
    exit 1
    ;;
esac
```

And this as `Dockerfile`, with your programs in the directory `app`:

```dockerfile
FROM debian:12-slim
RUN apt-get update \
  && apt-get install -y --no-install-recommends ca-certificates curl jq \
  && rm -rf /var/lib/apt/lists/*
COPY app/ /app/
COPY entrypoint.sh /entrypoint.sh
ENTRYPOINT ["sh", "/entrypoint.sh"]
```

```bash
docker build -t registry.example.com/data-pipeline:v1.0.0 .
docker push registry.example.com/data-pipeline:v1.0.0
```

If the registry needs a login, add a pull secret to the `default` ServiceAccount of `acme-corp`, because a job can't name one:

```bash
kubectl create secret docker-registry my-registry -n acme-corp \
  --docker-server=registry.example.com --docker-username=<username> --docker-password=<password>
kubectl patch serviceaccount default -n acme-corp \
  -p '{"imagePullSecrets":[{"name":"my-registry"}]}'
```

## Step 3: Define the Jobs

One file per stage. The script in the next step replaces `RUN_ID`, so that each run creates new jobs.

`extract.yaml`:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: extract-RUN_ID
  namespace: acme-corp
  labels:
    app: data-pipeline
    run: run-RUN_ID
spec:
  tenantRef: acme-corp
  trigger:
    type: manual
  agents:
    - role: extractor
      image: registry.example.com/data-pipeline:v1.0.0
  ttlAfterCompletion: 86400    # Keep the job and its logs for 1 day
```

`validate.yaml`:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: validate-RUN_ID
  namespace: acme-corp
  labels:
    app: data-pipeline
    run: run-RUN_ID
spec:
  tenantRef: acme-corp
  trigger:
    type: manual
  agents:
    - role: validator
      image: registry.example.com/data-pipeline:v1.0.0
  ttlAfterCompletion: 86400
```

`transform.yaml` starts two agents, which run in parallel:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: transform-RUN_ID
  namespace: acme-corp
  labels:
    app: data-pipeline
    run: run-RUN_ID
spec:
  tenantRef: acme-corp
  trigger:
    type: manual
  agents:
    - role: transformer
      image: registry.example.com/data-pipeline:v1.0.0
      maxReplicas: 2           # Same number as --parts in entrypoint.sh
  ttlAfterCompletion: 86400
```

`aggregate.yaml`:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: aggregate-RUN_ID
  namespace: acme-corp
  labels:
    app: data-pipeline
    run: run-RUN_ID
spec:
  tenantRef: acme-corp
  trigger:
    type: manual
  agents:
    - role: aggregator
      image: registry.example.com/data-pipeline:v1.0.0
  ttlAfterCompletion: 86400
```

## Step 4: Run the Pipeline

Save this as `run-pipeline.sh` next to the job files:

```bash
#!/usr/bin/env bash
set -euo pipefail

# Without an argument, start a new run
run=${1:-$(date +%Y%m%d%H%M%S)}
echo "Run: $run"

# Report the result, if WEBHOOK_URL is set
notify() {
  local status=$? result=success
  [ "$status" -eq 0 ] || result=failed
  if [ -n "${WEBHOOK_URL:-}" ]; then
    curl -sS -X POST "$WEBHOOK_URL" -H "Content-Type: application/json" \
      -d "{\"pipeline\":\"data-pipeline\",\"run\":\"$run\",\"status\":\"$result\"}" || true
  fi
}
trap notify EXIT

# Submit <stage>.yaml, unless the job exists, and wait until it has finished
run_job() {
  local job="$1-$run" phase
  if ! kubectl get agentjob "$job" -n acme-corp > /dev/null 2>&1; then
    sed "s/RUN_ID/$run/g" "$1.yaml" | kubectl create -f -
  fi
  kubectl wait "agentjob/$job" -n acme-corp \
    --for=jsonpath='{.status.completedAt}' --timeout=2h
  phase=$(kubectl get agentjob "$job" -n acme-corp -o jsonpath='{.status.phase}')
  echo "$job: $phase"
  [ "$phase" = Succeeded ]
}

run_job extract
run_job validate
run_job transform
run_job aggregate
```

```bash
bash run-pipeline.sh
```

The script stops at the first job that doesn't succeed. It needs a recent `kubectl`, such as 1.31, to wait for a field without giving a value. It has to keep running until the last stage, so start it from a CI system or another place that stays up. To run the pipeline daily, start it from a scheduler you already have.

## Step 5: Follow the Run

In another terminal, set `run` to the ID that the script printed:

```bash
run=20260903103045

# The jobs of this run, as they are submitted (Ctrl+C to stop)
kubectl get agentjobs -n acme-corp -l run=run-$run --watch
```

Once a stage has started, follow the logs of its agents:

```bash
kubectl logs -n acme-corp extract-$run-extractor --follow
kubectl logs -n acme-corp validate-$run-validator --follow

# Both transformers
kubectl logs -n acme-corp -l muto.io/job=transform-$run --prefix --follow

kubectl logs -n acme-corp aggregate-$run-aggregator --follow
```

When the script has finished, the result is in the bucket:

```bash
aws s3 ls s3://company-data/runs/$run/
aws s3 cp s3://company-data/runs/$run/output.parquet ./output.parquet
```

## Key Features Demonstrated

### 1. Dependencies

The order of the stages is in the script. A stage starts only after the previous job is `Succeeded`, which means that all its agents exited with code 0.

### 2. Parallel Execution

Both transformers belong to one job, so they start together, and each works out its part of the data from its Pod name. The aggregator starts when both have succeeded.

### 3. Timeouts

Jobs have no timeout. `timeout` in the entrypoint stops a program that hangs, and the agent then counts as failed. The `--timeout` in the script covers what the entrypoint can't, such as a Pod that never starts; the job itself stays until you delete it.

### 4. Repeating a Failed Stage

The script skips stages that have already succeeded in the same run. After a failure, fix the cause, delete the failed job, and start the script again with the run ID:

```bash
kubectl delete agentjob transform-$run -n acme-corp
bash run-pipeline.sh "$run"
```

This works until the jobs are deleted by their `ttlAfterCompletion`; afterwards the script runs all stages again. A stage overwrites its output, so it is safe to repeat.

## Modifications for Your Use Case

### Add More Stages

To check the quality of the data before the aggregation, add a `quality-checker` case to `entrypoint.sh` and build the image with a new tag. Save this as `check.yaml`, and add `run_job check` before `run_job aggregate`:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: check-RUN_ID
  namespace: acme-corp
  labels:
    app: data-pipeline
    run: run-RUN_ID
spec:
  tenantRef: acme-corp
  trigger:
    type: manual
  agents:
    - role: quality-checker
      image: registry.example.com/data-pipeline:v1.1.0
  ttlAfterCompletion: 86400
```

### Scale Parallel Processing

For larger datasets, raise `maxReplicas` in `transform.yaml`. An agent isn't told how many there are, so change `--parts` and the inputs of the aggregator in `entrypoint.sh` to match.

### Give a Stage More Resources

Requests and limits belong to the namespace, so all stages have the same. If one needs more, raise the values in `limits.yaml` and apply it again before the next run. See [Setting Requests and Limits](../best-practices.md#setting-requests-and-limits).

### Retry Transient Errors

Muto starts each agent once. Retry short failures, such as a network timeout, in the agent; see [Retries](../scheduling-agent-jobs.md#retries).

### Overlap the Stages

To let a stage start with the first results of the previous one, run them as agents of one job that exchange messages. See [Message-Driven Coordination](../multi-agent-patterns.md#pattern-5-message-driven-coordination).

## Monitoring and Debugging

### Check Job Progress

```bash
# Phase of each job of the run
kubectl get agentjobs -n acme-corp -l run=run-$run

# Which agents of a job have finished
kubectl get agentjob transform-$run -n acme-corp -o json | jq '.status.agentResults'
```

### Debug Failures

```bash
# Logs of all agents of the failed job
kubectl logs -n acme-corp -l muto.io/job=transform-$run --prefix --tail=-1

# Exit codes; 124 means that the timeout was reached
kubectl get pods -n acme-corp -l muto.io/job=transform-$run -o json | jq '
  .items[] | {name: .metadata.name, exitCode: .status.containerStatuses[0].state.terminated.exitCode}'

# Why a Pod doesn't start
kubectl describe pods -n acme-corp -l muto.io/job=transform-$run
```

If a job has no phase or stays `Pending`, look in the operator's log:

```bash
kubectl logs -n muto-system deployment/muto-operator | grep "transform-$run"
```

### Performance Analysis

```bash
# Start and end of each stage
kubectl get agentjobs -n acme-corp -l run=run-$run -o json | jq '
  .items[] | {name: .metadata.name, startedAt: .status.startedAt, completedAt: .status.completedAt}'

# Resource usage of running agents (needs metrics-server)
kubectl top pods -n acme-corp -l muto.io/job=transform-$run
```

## Next Steps

- **[Scheduling Agent Jobs](../scheduling-agent-jobs.md)** - Learn all job options
- **[Multi-Agent Patterns](../multi-agent-patterns.md)** - Learn other orchestration patterns
- **[Best Practices](../best-practices.md)** - Optimize for production scale
- **[Custom Reconciler Example](./custom-reconciler.md)** - Write custom orchestration logic

---
