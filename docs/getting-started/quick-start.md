# Quick Start: Get Running in 5 Minutes

Get Muto up and running locally to see it in action. The operator runs on your machine and manages a local Kubernetes cluster.

## Prerequisites

- **Go 1.27+**: Download from [golang.org](https://golang.org/dl/)
- **Docker**: [Download Docker Desktop](https://www.docker.com/products/docker-desktop)
- **kind**: Kubernetes in Docker - `go install sigs.k8s.io/kind@latest`
- **kubectl**: Kubernetes CLI - see [Development Setup](../development/setup.md#kubectl)
- **make** and **git**: Standard build tools (macOS/Linux; on Windows, use WSL2)

**Verify installations:**
```bash
go version                  # Should show 1.27+
docker version              # Should show Docker CLI and server
kind version                # Should show kind v0.x.x
kubectl version --client    # Should show client version
make --version              # Should show GNU Make
```

If `kind` isn't found, add Go's binary directory to your `PATH`: `export PATH="$PATH:$(go env GOPATH)/bin"`.

## Step 1: Create a Local Kubernetes Cluster

Clone the repository and create a local Kubernetes cluster using kind:

```bash
git clone https://github.com/muto-io/muto.git
cd muto
make kind-up
```

This command:
- Creates a kind cluster named `muto-dev`
- Sets the kubectl context to the new cluster
- Installs Muto's CRDs

**Verify the cluster is running:**
```bash
kubectl cluster-info
kubectl get nodes
```

Expected output: Three nodes, `muto-dev-control-plane`, `muto-dev-worker` and `muto-dev-worker2`. After a short time all are in Ready state.

## Step 2: Build Muto Binaries

Build the Muto operator and MCP server:

```bash
make build
```

This creates:
- `./bin/muto-operator` - Kubernetes controller that manages agent jobs
- `./bin/muto-mcp` - MCP server for Claude/LLM integration

**Verify binaries exist:**
```bash
ls -lh bin/
```

## Step 3: Run the Muto Operator

Start the Muto operator. It uses your current kubectl context, and stays in the foreground:

```bash
./bin/muto-operator
```

You should see output like:
```
{"level":"info","ts":1788431445.12,"logger":"muto-operator","msg":"platform adapter initialized","platform":"k8s","type":"*tracing.tracedPlatformAdapter"}
{"level":"info","ts":1788431445.12,"logger":"muto-operator","msg":"starting muto-operator","platform":"k8s"}
```

**Open another terminal in the same `muto` directory**, and use it for all following steps. Verify that the operator is running:
```bash
curl http://localhost:8081/readyz
```

Expected output: `ok`. The operator runs on your machine, so there is no Pod for it in the cluster.

## Step 4: Create Your First Agent Job

Every job belongs to a Tenant. Create one, and wait until the operator has created its namespace:

```bash
kubectl apply -f - << 'YAML'
apiVersion: muto.io/v1alpha1
kind: Tenant
metadata:
  name: tenant-a
spec:
  namespace: tenant-a
  isolationTier: shared
  messageBus:
    type: nats
YAML
kubectl wait tenant/tenant-a --for=jsonpath='{.status.ready}'=true --timeout=60s
```

You don't need a NATS server: the field is required, but Muto doesn't connect to one.

Then create a job in that namespace:

```bash
kubectl apply -f - << 'YAML'
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: quick-start
  namespace: tenant-a
spec:
  tenantRef: tenant-a
  trigger:
    type: manual
  agents:
    - role: greeter
      image: hello-world:latest
YAML
```

**Monitor the job:**
```bash
# Wait until the job has succeeded
kubectl wait agentjob/quick-start -n tenant-a \
  --for=jsonpath='{.status.phase}'=Succeeded --timeout=2m

# Check job status
kubectl get agentjobs -n tenant-a

# Show the agent's output; its Pod is named <job>-<role>
kubectl logs -n tenant-a quick-start-greeter
```

Expected: The job goes from `Pending` to `Running` to `Succeeded`, and the output starts with `Hello from Docker!`, the message of the `hello-world` image.

## Step 5: Run the MCP Server (Optional)

The MCP server lets Claude or other MCP clients start agents. It communicates over standard input and output, so the client starts it; there is no port to connect to. For Claude Code:

```bash
claude mcp add --scope user muto -- "$PWD/bin/muto-mcp"
```

For other clients, configure the absolute path of `bin/muto-mcp` as the command of a stdio server.

The server only starts agents for a Tenant that exists, such as `tenant-a` from this guide. [Limit tenants and images](../api-reference/mcp-tools.md#access) if others can influence what the client does.

The client can then:
- Schedule agent jobs
- Query job status
- Cancel running jobs

The server starts Pods directly, in the namespace `default` unless `MUTO_NAMESPACE` names another one. It doesn't create `AgentJob` resources, so its jobs don't show up in `kubectl get agentjobs`, and it forgets them when it stops.

It can run one agent per tenant at a time. The Pod is always named `muto-<tenant>-worker`, and it stays after the agent has finished, because the `ttl` of the job is accepted but not acted on. Until you delete the Pod, scheduling another job for the tenant fails with `already exists`. For the tenant `tenant-a` and the default namespace:

```bash
kubectl logs muto-tenant-a-worker -n default          # the agent's output
kubectl delete pod muto-tenant-a-worker -n default    # before the next job
```

On a cluster you share, that Pod can belong to someone else's job. Note the UID of your Pod right after you schedule a job, and compare it before you delete the Pod, as described in [Check that the Pod is yours](../api-reference/mcp-tools.md#check-that-the-pod-is-yours).

## Clean Up

Stop the operator with Ctrl+C, then delete the cluster with everything in it:

```bash
make kind-down
```

## What's Next?

- **[Example: Simple Job](../usage/examples/simple-job.md)** - Run your own image as an agent
- **[Core Concepts](./concepts.md)** - Understand tenants, jobs and agents
- **[Architecture Overview](./architecture-overview.md)** - Understand how it works
- **[Multi-Agent Patterns](../usage/multi-agent-patterns.md)** - Build complex workflows
- **[Install on Kubernetes](../deployment/k8s.md)** - Deploy to a real K8s cluster
- **[Configuration](../configuration/environment-variables.md)** - Customize behavior

## Troubleshooting

### Cluster creation fails
```bash
# Check Docker is running
docker ps

# If a cluster with this name exists, delete it first
make kind-down
make kind-up
```

### Operator won't start
```bash
# Check cluster is accessible
kubectl cluster-info
```

If the operator reports `address already in use`, another program uses port 8080 or 8081. Choose other ports:

```bash
MUTO_METRICS_BIND_ADDRESS=:9080 MUTO_HEALTH_PROBE_BIND_ADDRESS=:9081 ./bin/muto-operator
```

### Job has no phase or stays Pending

Look for errors in the operator's terminal; the job's status contains none. Then check that the Tenant is ready, and that the job is in the Tenant's namespace:

```bash
kubectl get tenant tenant-a -o yaml
kubectl get agentjobs -A
```

### Job stays Running

The Pod may be waiting for its image or for free resources:

```bash
kubectl describe pod quick-start-greeter -n tenant-a
```

---

**Time to production:** This is a local dev setup. For production, see [Kubernetes Deployment](../deployment/k8s.md) or [CloudFoundry Deployment](../deployment/cf.md).
