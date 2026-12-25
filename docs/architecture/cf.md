# CloudFoundry Platform Architecture

Muto's CloudFoundry adapter runs agents as CloudFoundry tasks. This section describes how Muto integrates with CloudFoundry.

## Deployment Model

The operator runs as a CloudFoundry app. It starts agents through the CF API, but `Tenant` and `AgentJob` are Kubernetes resources here too, so the operator also needs access to a Kubernetes API with Muto's CRDs:

```
┌─────────────────────────┐
│ Kubernetes API          │
│ (Tenants, AgentJobs)    │
└───────────▲─────────────┘
            │ watches resources, updates their status
┌───────────┼───────────────────────────────────────┐
│           │  CloudFoundry Platform                │
│  ┌────────┴───────────────────────────────────┐   │
│  │  muto-operator (CF app)                    │   │
│  │  ├─ Reconcilers                            │   │
│  │  └─ Platform adapter (CloudFoundry)        │   │
│  └────────┬───────────────────────────────────┘   │
│           │ manages runner apps and tasks         │
│           │ via CF API                            │
│           ▼                                       │
│  ┌────────────────────────────────────────────┐   │
│  │  Tenant spaces (created by you)            │   │
│  │  ├─ tenant-a                               │   │
│  │  │  └─ Runner apps and their tasks         │   │
│  │  └─ tenant-b                               │   │
│  │     └─ Runner apps and their tasks         │   │
│  └────────────────────────────────────────────┘   │
└───────────────────────────────────────────────────┘
```

You create and delete jobs with `kubectl`, not with `cf`.

## CF Concepts Mapping

Muto concepts map to CloudFoundry abstractions:

| Muto Concept | CF Mapping | Description |
|--------------|-----------|-------------|
| Tenant | Space, or org with a `muto-agents` space | Where the tenant's agents run |
| AgentJob | Group of tasks | Unit of work |
| Role | Runner app | App whose image or droplet the tasks use |
| Agent | Task | Individual agent instance |

## Job Execution on CloudFoundry

When an AgentJob is created, the operator:

1. **Finds the tenant's space**. It must exist; the operator doesn't create orgs or spaces
2. **Finds or pushes the runner app** of each role. A staged app `muto-<tenant>-<role>` is used if there is one. Otherwise the operator pushes the role's `image` as a Docker app, and the job stays `Pending` while CF stages it
3. **Starts a task for each agent** with the role's `command`
4. **Checks the tasks** every 5 seconds via the CF API
5. **Records the results** in the AgentJob's status

Muto creates no service instances or bindings. See [Agent runner apps](https://github.com/muto-io/muto/blob/main/deploy/cf/README.md#agent-runner-apps) for the requirements.

## CF Task Model

A CF Task is a short-lived process that runs to completion:

```
┌──────────────────┐
│  AgentJob        │
│                  │
│  Agent 1 ──────► Task 1 (running on CF)
│  Agent 2 ──────► Task 2 (running on CF)
│  Agent 3 ──────► Task 3 (running on CF)
│                  │
└──────────────────┘
     │
     ▼
  All tasks finished -> Job status updated
```

**Task states:**
1. **PENDING** -> CF scheduling the task
2. **RUNNING** -> Task executing
3. **SUCCEEDED** -> Task exited with code 0
4. **FAILED** -> Task exited with non-zero code, or was cancelled
5. **CANCELING** -> Task is being terminated; Muto already counts it as failed

### Task names and retries

A task spawned for an AgentJob is named `<job>-<role>-<job UID>`, or `<job>-<role>-<index>-<job UID>` when the job has several agents with that role. Commas and percent signs become `_`, and a name over 255 characters is shortened with a hash.

Before starting a task, the operator looks for one with that exact name in the tenant's space. If it exists, in any state, it is reused, so a retry does not run the agent twice. Tasks that Cloud Foundry recorded but never started are ignored.

## Multi-Tenancy on CloudFoundry

The operator's `CF_ISOLATION_TIER` decides where agents run, for all its tenants:

- `shared`: each tenant has a space, named after the tenant, in the org `CF_SHARED_ORG`
- `dedicated`: each tenant has an org, named after the tenant, with a space `muto-agents`

The `isolationTier` of a Tenant has no effect. See [CloudFoundry Isolation](../configuration/multi-tenant-setup.md#cloudfoundry-isolation) for the commands that create the orgs and spaces.

What a space or org isolates is up to its configuration, which Muto doesn't touch:

- **Roles**: Whoever has the role Space Developer in a space can see and change its apps and tasks. Give tenants roles only in their own space or org
- **Quotas**: Set a space or org quota to limit memory and instances
- **Network**: Set application security groups to limit outgoing traffic

The operator itself uses one CF account (`CF_USERNAME`) for all tenants, which needs Space Developer in every tenant's space.

## Configuration Management

Apps that Muto pushes get two variables, `MUTO_TENANT` and `MUTO_ROLE`. The job name and the message bus topic aren't passed on CloudFoundry, and an AgentJob can't set further variables. Use the `command` for values that differ between jobs:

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
      image: acme/extractor:v1
      command: ./extract --source s3://bucket/input
```

Don't put credentials in the `command`: it is stored in the AgentJob.

### Variables and Service Bindings

For credentials, push the role's runner app yourself and bind services to it. Its tasks then find them in `VCAP_SERVICES`:

```bash
cf target -o muto-platform -s tenant-a
cf push muto-tenant-a-extractor --task     # CF CLI v8
cf set-env muto-tenant-a-extractor MUTO_TENANT tenant-a
cf set-env muto-tenant-a-extractor MUTO_ROLE extractor
cf bind-service muto-tenant-a-extractor tenant-a-nats
```

`tenant-a-nats` stands for a service instance that you created. Muto sets no variables on an app you push yourself.

## Scaling Model

### Number of Tasks
`maxReplicas` is the number of tasks started for a role, all at once:

```yaml
agents:
  - role: worker
    image: acme/worker:v1
    command: ./work
    maxReplicas: 5  # Starts 5 parallel tasks
```

### Resource Allocation
An AgentJob has no fields for memory or disk, and Muto sets none on its tasks, so the platform's defaults apply. A task that needs more than the default can't be configured through Muto.

### Quotas
CF enforces the quotas of the space and org. When a quota is used up, CF rejects new tasks, and the job stays `Pending` while the operator retries.

## Monitoring and Observability

### Agent Logs
A task's output is in the logs of its runner app:

```bash
cf target -o muto-platform -s tenant-a
cf apps                                   # find the runner app
cf tasks <runner-app>
cf logs <runner-app> --recent
```

CF keeps only recent logs. Use a log drain if you need them longer.

### Job Status
The state of the job is in the AgentJob, as on Kubernetes. The agent IDs in its status are the GUIDs of the tasks:

```bash
kubectl get agentjob data-pipeline -n tenant-a -o yaml
```

### Metrics
The operator serves the same metrics as on Kubernetes on `:8080/metrics` inside its container, including the `muto_*` job metrics. There are none that are specific to CF, such as quota usage.

## Advantages of CloudFoundry Platform

✅ **Managed runtime** - No nodes to manage for the agents  
✅ **Service brokers** - Managed services (databases, queues, etc.) for runner apps you push yourself  
✅ **Existing setup** - Uses your orgs, spaces, roles and quotas  

## Limitations vs Kubernetes

- Needs a Kubernetes API for Muto's resources in addition to CF
- Agents get fewer variables: no job name, topic or A2A gateway
- Every agent needs a `command`
- Runner apps pushed by Muto aren't deleted automatically
- The MCP server can't start CF tasks
- Muto finds out about finished tasks by polling

## Related Documentation

- [:octicons-book-24: **Platform Design**](./platform-design.md) - Adapter abstraction
- [:octicons-book-24: **Architecture Overview**](./overview.md) - System architecture
- [:octicons-book-24: **Deployment**](../deployment/cloudfoundry/install.md) - CF installation guide
