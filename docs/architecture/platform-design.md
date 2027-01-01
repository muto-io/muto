# Platform Design: Kubernetes & CloudFoundry Adapters

Muto runs agents on Kubernetes or CloudFoundry through adapters. This document describes how platform-specific details are abstracted behind a unified interface.

## Overview

The reconciler for jobs doesn't care whether agents run on Kubernetes or CloudFoundry. Platform differences are handled by adapters that implement a common interface.

```
Muto Core (Platform-agnostic)
    ├─ AgentJobReconciler (operator)
    └─ Scheduler (MCP server)
         │
         ├─ PlatformAdapter Interface
         │   ├─ SpawnAgent()
         │   ├─ TerminateAgent()
         │   ├─ WatchAgent()
         │   └─ AgentStatus()
         │
         ├──────────┐
         ▼          ▼
      K8s       CloudFoundry
     Adapter     Adapter (operator only)
         │          │
         ▼          ▼
       Pods       Tasks
```

Only the agents move between platforms. `Tenant`, `AgentJob` and `AgentFleet` are Kubernetes resources in both cases, so the operator needs a Kubernetes API with Muto's CRDs on CloudFoundry too.

## PlatformAdapter Interface

All platform adapters implement `PlatformAdapter` from `core/scheduler`, which works on single agents, not on jobs:

- **SpawnAgent** - Start one agent and return its ID
- **TerminateAgent** - Stop an agent
- **AgentStatus** - Return nothing while the agent runs, or how it finished
- **OwnsAgent** - Report whether an agent ID belongs to a job. The operator asks before it polls or terminates an ID from `status.agentIDs`, and skips one that doesn't
- **WatchAgent** - Return a channel that receives the agent's result. Only the scheduler of the MCP server uses it; the operator calls `AgentStatus`

Each adapter translates an agent into a platform-specific resource (a K8s Pod or a CF task).

## Kubernetes Adapter

### Job Execution Model

Each agent of an `AgentJob` becomes one Pod:

```yaml
# Muto AgentJob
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
      image: myorg/extractor:v1
  messageBus:
    topic: tenant.tenant-a.data-pipeline
```

The adapter creates this Pod for it:

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: data-pipeline-extractor
  namespace: tenant-a
  labels:
    muto.io/tenant: tenant-a
    muto.io/job: data-pipeline
    muto.io/role: extractor
spec:
  containers:
  - name: extractor
    image: myorg/extractor:v1
    env:
    - name: MUTO_TENANT
      value: tenant-a
    - name: MUTO_ROLE
      value: extractor
    - name: MUTO_JOB_ID
      value: data-pipeline
    - name: MUTO_MESSAGEBUS_TOPIC
      value: tenant.tenant-a.data-pipeline
  restartPolicy: Never
```

That is all Muto sets, except that it gives the image `busybox:latest` a command that sleeps for 30 seconds. The Pod has no resource requests or limits, no security context, no volumes, and runs as the namespace's `default` ServiceAccount. Anything else has to come from the namespace, for example a [`LimitRange`](../usage/best-practices.md#setting-requests-and-limits) for resources.

### Multi-Tenancy in Kubernetes

Each tenant has its own namespace:

```
Kubernetes Cluster
├─ Namespace: tenant-a          (created by the operator)
│  ├─ AgentJobs of tenant-a
│  └─ Pods: data-pipeline-extractor, ...
│
├─ Namespace: tenant-b          (created by the operator)
│  ├─ AgentJobs of tenant-b
│  └─ Pods: report-builder, ...
│
└─ Namespace: muto-system
   └─ Deployment: muto-operator
```

The operator starts no agents for a job that isn't in the namespace of its Tenant.

The namespace is the only thing Muto creates. On its own it doesn't stop Pods of different tenants from reaching each other, or limit what they use. RBAC for the tenant's users, `NetworkPolicy` and `ResourceQuota` are up to you; see [What You Still Have to Set Up Yourself](../configuration/multi-tenant-setup.md#what-you-still-have-to-set-up-yourself).

### Pod Creation Flow

```
AgentJob created
        │
        ▼
┌────────────────────────────────┐
│ AgentJobReconciler.Reconcile() │
│ - Tenant exists?               │
│ - Job in its namespace?        │
└───────────┬────────────────────┘
            │  for each agent
            ▼
┌────────────────────────────────┐
│ K8sAdapter.SpawnAgent()        │
│ - Build the Pod                │
│ - client.Create(pod)           │
└───────────┬────────────────────┘
            │
            ▼
┌────────────────────────────────┐
│ Update AgentJob                │
│ status.phase: Running          │
└────────────────────────────────┘
```

If the Pod already exists with the same labels, a retry reuses it.

### Agent Status

The operator doesn't watch Pods. It asks the adapter for each agent every 5 seconds, and the adapter reads the Pod's phase. A Pod that is gone counts as failed.

## CloudFoundry Adapter

### Job Execution Model

Each agent becomes a CF task. Tasks need an app to run on, the *runner app* of the role:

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
      image: myorg/extractor:v1
      command: ./run.sh          # required on CloudFoundry
```

- If a staged app `muto-tenant-a-extractor` exists in the tenant's space, the adapter uses it and ignores `image`
- Otherwise it pushes the image as a Docker app named `muto-tenant-a-extractor-<hash>`. The job stays `Pending` while CF stages it

It then does the equivalent of:

```bash
cf run-task muto-tenant-a-extractor-<hash> --command "./run.sh" \
  --name data-pipeline-extractor-<job UID>
```

The adapter sets no memory or disk size for the task, so the platform's defaults apply.

### Multi-Tenancy in CloudFoundry

The operator's `CF_ISOLATION_TIER` decides where a tenant's tasks run:

```
CF_ISOLATION_TIER=shared             CF_ISOLATION_TIER=dedicated

CF Org: <CF_SHARED_ORG>              CF Org: tenant-a
├─ Space: tenant-a                   └─ Space: muto-agents
│  └─ Runner apps and tasks             └─ Runner apps and tasks
└─ Space: tenant-b                   CF Org: tenant-b
   └─ Runner apps and tasks          └─ Space: muto-agents
                                        └─ Runner apps and tasks
```

This applies to all tenants of an operator; the `isolationTier` of a Tenant isn't read. The orgs and spaces must exist before a tenant's first job. The adapter doesn't create them, and it doesn't set roles, quotas or security groups on them.

### Environment Variables and Secrets

Apps that Muto pushes get `MUTO_TENANT` and `MUTO_ROLE`, and nothing else. Muto has no CredHub integration and binds no services.

If an agent needs more, push the runner app `muto-<tenant>-<role>` yourself. Its tasks see the variables and service bindings that you give the app:

```bash
cf target -o muto-production -s tenant-a
cf push muto-tenant-a-extractor --task     # CF CLI v8
cf set-env muto-tenant-a-extractor PIPELINE_SOURCE s3://bucket/input
cf bind-service muto-tenant-a-extractor tenant-a-credentials
```

Muto sets no variables on such an app, so add `MUTO_TENANT` and `MUTO_ROLE` in the same way if the agent reads them.

### Agent Status

As on Kubernetes, the operator asks for each agent every 5 seconds. The adapter reads the task's state through the CF API.

## Platform Agnostic Core

The job reconciler and the scheduler never create Pods or tasks directly; they always go through the adapter interface. This allows:

1. **Easy testing**: Mock adapters for unit tests
2. **Same resources**: Both platforms use the same `AgentJob`, except that CloudFoundry needs a `command`
3. **Extension**: A new platform needs a new adapter, not a new reconciler

## Adapter Selection

One operator uses one platform for all its tenants, chosen with [`MUTO_PLATFORM`](../configuration/environment-variables.md#muto_platform):

```bash
MUTO_PLATFORM=k8s   # default
MUTO_PLATFORM=cf    # also needs the CF_* variables
```

A `Tenant` has no field for the platform. The MCP server always uses the Kubernetes adapter.

## Extensibility

There is no plugin mechanism. Adding a platform is a change to Muto's code:

1. **Implement `PlatformAdapter`** (4 methods) in a package under `platform/`
2. **Add a case** for it to the `MUTO_PLATFORM` switch in `cmd/muto-operator/main.go`
3. **Test it** with a fake client for the platform, like the tests in `platform/cf`

The job reconciler doesn't change.

---

## Next Steps

- **[Agent Lifecycle](./agent-lifecycle.md)** - Job states and transitions
- **[Reconcilers](./reconcilers.md)** - How adapters are used in reconciliation loops
- **[Concepts (Platform)](../getting-started/concepts.md#platform)** - Return to core concepts
