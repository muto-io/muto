# Example: Simple Hello World Job

A minimal example to get started with Muto agent jobs.

## Overview

This example runs the simplest possible agent job: a single agent that prints a message and exits. It shows the basic concepts and verifies your Muto installation. After that, you replace the image with your own.

## Prerequisites

- The Muto operator is running, either in the cluster (`kubectl get deployment -n muto-system muto-operator`) or on your machine as in the [Quick Start](../../getting-started/quick-start.md)
- kubectl is configured to access your cluster
- The cluster can pull images from Docker Hub
- `jq` is installed, for reading the job's status
- Docker, if you want to [use your own image](#use-your-own-image)

## Step 1: Create a Tenant

Every job belongs to a Tenant, which names the namespace that its jobs run in. Save this as `tenant.yaml`:

```yaml
apiVersion: muto.io/v1alpha1
kind: Tenant
metadata:
  name: tenant-a
spec:
  namespace: tenant-a
  isolationTier: shared
  messageBus:
    type: nats
```

Create it, and wait until the operator has created the namespace:

```bash
kubectl apply -f tenant.yaml
kubectl wait tenant/tenant-a --for=jsonpath='{.status.ready}'=true --timeout=60s
```

This needs no NATS server. The Tenant has to name a message bus type, but Muto doesn't connect to one.

## Step 2: Create the Job

Save this as `hello-world.yaml`:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: hello-world
  namespace: tenant-a              # the Tenant's spec.namespace
spec:
  tenantRef: tenant-a              # the Tenant's name
  trigger:
    type: manual
  agents:                          # List of agents
    - role: greeter                # Name of the agent's role
      image: hello-world:latest    # Container image
```

```bash
kubectl create -f hello-world.yaml
```

Expected output:
```
agentjob.muto.io/hello-world created
```

The operator starts the job right away.

## Step 3: Monitor Job Execution

### Check Job Status

```bash
kubectl get agentjob hello-world -n tenant-a

# Expected output while the job runs:
# NAME          PHASE     ACTIVEAGENTS
# hello-world   Running   1
```

### Watch Status Changes

```bash
# Watch the jobs of the tenant (Ctrl+C to stop)
kubectl get agentjobs -n tenant-a --watch

# Or wait until the job has succeeded
kubectl wait agentjob/hello-world -n tenant-a \
  --for=jsonpath='{.status.phase}'=Succeeded --timeout=2m
```

The operator checks running agents every 5 seconds, so the job finishes a few seconds after its agent.

### Look at the Pod

Each agent is a Pod named `<job>-<role>`:

```bash
kubectl get pods -n tenant-a -l muto.io/job=hello-world
kubectl describe pod hello-world-greeter -n tenant-a
```

## Step 4: View Job Output

The agent's output is the log of its Pod:

```bash
kubectl logs -n tenant-a hello-world-greeter

# Expected output starts with:
# Hello from Docker!
# This message shows that your installation appears to be working correctly.
```

For a job with several agents, select the Pods by the job's name:

```bash
kubectl logs -n tenant-a -l muto.io/job=hello-world --prefix --tail=-1
```

## Step 5: Verify Completion

```bash
kubectl get agentjob hello-world -n tenant-a -o jsonpath='{.status}' | jq
```

Expected output:

```json
{
  "agentIDs": [
    "tenant-a/hello-world-greeter"
  ],
  "agentKeys": [
    "greeter/0"
  ],
  "agentResults": {
    "tenant-a/hello-world-greeter": "Succeeded"
  },
  "completedAt": "2026-09-03T10:30:50Z",
  "phase": "Succeeded",
  "startedAt": "2026-09-03T10:30:45Z"
}
```

## Step 6: Cleanup

```bash
# Deletes the job and its Pod, including the log
kubectl delete agentjob hello-world -n tenant-a
```

Keep the Tenant for the variations below. When you no longer need it, delete its remaining jobs, the Tenant and the namespace. The Tenant's finalizer has to be removed by hand, see [Tenant deletion](../../api-reference/crd-types.md#deletion):

```bash
kubectl delete agentjobs --all -n tenant-a
kubectl delete tenant tenant-a --wait=false
kubectl patch tenant tenant-a --type merge -p '{"metadata":{"finalizers":null}}'
kubectl delete namespace tenant-a
```

## Key Concepts

**Agent**: The `greeter` agent is one container. Muto starts the image with its own entrypoint; an `AgentJob` can't set arguments or environment variables. The agent is finished when the container exits, and exit code 0 means success.

**Tenant**: `tenant-a` owns the job. The job must be in the Tenant's namespace, otherwise no agent is started.

**Image**: `hello-world` prints a message and exits. For real work you use your own images, as in the next section.

## Variations

### Use Your Own Image

What an agent does is defined by its image. This one prints the variables that Muto sets. Save the script as `greet.sh`:

```sh
#!/bin/sh
echo "Hello from Muto agent!"
echo "Tenant: $MUTO_TENANT"
echo "Job:    $MUTO_JOB_ID"
echo "Role:   $MUTO_ROLE"
echo "Topic:  $MUTO_MESSAGEBUS_TOPIC"
```

And this as `Dockerfile` next to it:

```dockerfile
FROM alpine:3.22
COPY greet.sh /greet.sh
ENTRYPOINT ["sh", "/greet.sh"]
```

Build the image and make it available to the cluster:

```bash
docker build -t my-greeter:v1 .

# For the kind cluster from the Quick Start:
kind load docker-image my-greeter:v1 --name muto-dev
```

For other clusters, push the image to a registry that the cluster can pull from, and use its full name in the job. Don't use the tag `latest` with `kind load`: Kubernetes then tries to pull the image from a registry.

If the registry needs a login, agents get it from the namespace's `default` ServiceAccount, because a job can't name a pull secret:

```bash
kubectl create secret docker-registry my-registry -n tenant-a \
  --docker-server=<registry> --docker-username=<username> --docker-password=<password>
kubectl patch serviceaccount default -n tenant-a \
  -p '{"imagePullSecrets":[{"name":"my-registry"}]}'
```

Then create this job:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: my-greeting
  namespace: tenant-a
spec:
  tenantRef: tenant-a
  trigger:
    type: manual
  agents:
    - role: greeter
      image: my-greeter:v1
  messageBus:
    topic: tenant.tenant-a.greetings   # passed to the agent as it is
```

After you have created the job, its log shows:

```
Hello from Muto agent!
Tenant: tenant-a
Job:    my-greeting
Role:   greeter
Topic:  tenant.tenant-a.greetings
```

### Run a Python Script

The same with Python. `agent.py`:

```python
import json
import os
from datetime import datetime, timezone

print(json.dumps({
    "message": "Hello from Python",
    "job": os.environ["MUTO_JOB_ID"],
    "timestamp": datetime.now(timezone.utc).isoformat(),
}, indent=2))
```

`Dockerfile`:

```dockerfile
FROM python:3.13-slim
COPY agent.py /agent.py
ENTRYPOINT ["python", "/agent.py"]
```

### Configure the Agent

A job can't pass its own environment variables. Put fixed settings into the image:

```dockerfile
FROM alpine:3.22
ENV APP_CONFIG=production
COPY greet.sh /greet.sh
ENTRYPOINT ["sh", "/greet.sh"]
```

For settings that differ between agents, let the entrypoint look at `MUTO_ROLE`. See [What a Job Can't Set](../scheduling-agent-jobs.md#what-a-job-cant-set) for secrets, volumes and other settings.

### Run Several Agents

`maxReplicas` starts several agents of a role. They all start together:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: many-greetings
  namespace: tenant-a
spec:
  tenantRef: tenant-a
  trigger:
    type: manual
  agents:
    - role: greeter
      image: hello-world:latest
      maxReplicas: 3
```

The Pods are named `many-greetings-greeter-0` to `many-greetings-greeter-2`.

### Set Resource Limits

Requests and limits are set for all agents in the namespace, with a `LimitRange`. Create it before the job:

```yaml
apiVersion: v1
kind: LimitRange
metadata:
  name: agent-defaults
  namespace: tenant-a
spec:
  limits:
    - type: Container
      defaultRequest:      # Minimum resources guaranteed
        cpu: "100m"        # 0.1 CPU cores
        memory: "64Mi"     # 64 MB RAM
      default:             # Maximum resources allowed
        cpu: "500m"        # 0.5 CPU cores
        memory: "256Mi"    # 256 MB RAM
```

### Delete the Job Automatically

`ttlAfterCompletion` deletes the job and its Pods some time after it has finished:

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: short-lived
  namespace: tenant-a
spec:
  tenantRef: tenant-a
  trigger:
    type: manual
  agents:
    - role: greeter
      image: hello-world:latest
  ttlAfterCompletion: 300    # 5 minutes
```

### Timeouts and Retries

A job has no timeout, and Muto doesn't restart failed agents. Both belong in the image; see [Timeouts](../scheduling-agent-jobs.md#timeouts) and [Retries](../scheduling-agent-jobs.md#retries).

## Common Issues

### Job Has No Phase or Stays Pending

The job's status contains no error message, so look in the operator's log:

```bash
# Operator in the cluster; if it runs on your machine, look in its terminal
kubectl logs -n muto-system deployment/muto-operator | grep hello-world

# Does the Tenant exist, and what is its namespace?
kubectl get tenant tenant-a -o yaml
```

**Solution**: If the phase is empty, the operator isn't running, the Tenant doesn't exist, or the job isn't in the Tenant's `spec.namespace`. If it is `Pending`, the operator can't create the Pod, for example because of a quota.

### Job Stays Running

The job is `Running` as soon as its Pods have been created. Check whether they have started:

```bash
kubectl get pods -n tenant-a -l muto.io/job=hello-world
kubectl describe pod hello-world-greeter -n tenant-a
```

**Solution**: `ErrImagePull` or `ImagePullBackOff` means that the image name is wrong or the cluster can't access the registry. `Pending` usually means that no node has enough free resources. If the Pod is `Running`, the agent hasn't exited yet.

### Job Failed

```bash
# The agent's output
kubectl logs -n tenant-a hello-world-greeter

# Its exit code
kubectl get pod hello-world-greeter -n tenant-a \
  -o jsonpath='{.status.containerStatuses[0].state.terminated.exitCode}'
```

**Solution**: Fix the agent, delete the job, and create it again. Creating a job with the name of an existing one fails.

## Next Steps

Now that you understand basic job execution:

1. **[Multi-Agent Workflow Example](./multi-agent-workflow.md)** - Build a pipeline of several jobs
2. **[Scheduling Agent Jobs](../scheduling-agent-jobs.md)** - Learn job configuration options
3. **[Multi-Agent Patterns](../multi-agent-patterns.md)** - Learn orchestration patterns
4. **[Best Practices](../best-practices.md)** - Optimize for production

---
