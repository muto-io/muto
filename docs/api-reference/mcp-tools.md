# MCP Tools Reference

`muto-mcp` is a Model Context Protocol (MCP) server that lets Claude and other MCP clients start, check and cancel agents.

| Tool | Arguments | Purpose |
|---|---|---|
| [`schedule_agent_job`](#schedule_agent_job) | `job_id`, `tenant_id`, `image`, `trigger_source`, `ttl` | Start an agent |
| [`get_job_status`](#get_job_status) | `job_id` | Phase of a job |
| [`cancel_job`](#cancel_job) | `job_id` | Delete a job's Pod |
| [`list_active_agents`](#list_active_agents) | `tenant_id` | Jobs of a tenant that haven't finished |
| [`describe_tenant`](#describe_tenant) | `tenant_id` | Number of those jobs |

All arguments are required.

## Limitations

The server has its own scheduler, separate from the operator. Know these limits before you use it:

- **Kubernetes only.** It ignores `MUTO_PLATFORM` and can't start Cloud Foundry tasks.
- **It creates Pods, not `AgentJob`s.** Its jobs don't show up in `kubectl get agentjobs`, in an `AgentFleet` or in the operator's metrics. The operator doesn't have to be running.
- **One agent per tenant at a time.** The Pod is always named `muto-<tenant_id>-worker`. While that Pod exists, even after it has finished, scheduling another job for the tenant fails with `already exists`. See [Run the next job](#run-the-next-job).
- **No automatic cleanup.** `ttl` is accepted but not acted on.
- **Jobs are kept in memory only.** When the server stops, it forgets them, but their Pods stay. An MCP client usually starts its own server process, so a new session doesn't know the jobs of an earlier one, and two clients don't see each other's jobs.
- **One namespace.** All Pods go to the namespace in `MUTO_NAMESPACE` (default `default`), whatever namespace the Tenant has. The namespace must exist.
- **The Tenant is only checked for existence.** Its namespace, isolation and readiness aren't used.
- **One agent per job.** Its role is always `worker`. For several agents, a message bus topic or automatic cleanup, create an [`AgentJob`](./crd-types.md#agentjob) instead.

The agent's container gets `MUTO_TENANT` and `MUTO_ROLE`, but no job ID, topic or A2A variables.

## Setup

The server talks over standard input and output, so the MCP client starts it. It has no port or URL. Build it from a clone of the repository, and register it with Claude Code:

```bash
make build
claude mcp add --scope user muto -- "$PWD/bin/muto-mcp"
```

With `--scope user`, the server is available in all your projects. Without it, Claude Code only offers it in the directory where you ran the command.

To start agents in another namespace, register the server with `MUTO_NAMESPACE`. If it is already registered, remove it first, because adding the same name again fails:

```bash
claude mcp remove --scope user muto   # only if already registered
claude mcp add --scope user muto --env MUTO_NAMESPACE=tenant-a -- "$PWD/bin/muto-mcp"
```

For other clients, configure the absolute path of `bin/muto-mcp` as the command of a stdio server.

### Access

The server uses your kubeconfig and its current context, or the service account when it runs in a Pod. It needs permission to `create`, `get` and `delete` Pods in its namespace, and to `get` Tenants (`tenants.muto.io`, cluster-wide).

It has no authentication: whoever can use the client acts with those permissions. The server refuses a job for a Tenant that doesn't exist, and requires `job_id` and `tenant_id` to be at most 63 lowercase letters, digits and hyphens. To restrict it further, set [`MUTO_MCP_ALLOWED_TENANTS`](../configuration/environment-variables.md#muto_mcp_allowed_tenants) and [`MUTO_MCP_ALLOWED_IMAGE_REGISTRIES`](../configuration/environment-variables.md#muto_mcp_allowed_image_registries). Without them, any image can be started for any Tenant. An AI client can be talked into doing that by text it reads, so set both where that matters.

---

## Results and Errors

Every tool returns one text. For `get_job_status`, `list_active_agents` and `describe_tenant` that text is JSON. Errors are also plain text, in a result with `isError: true`; there are no error codes:

```json
{
  "content": [{ "type": "text", "text": "get_job_status failed: get status: job \"summarise-42\" not found" }],
  "isError": true
}
```

A missing argument gives, for example, `required argument "trigger_source" not found`.

---

## schedule_agent_job

Creates the Pod and returns. It doesn't wait until the agent runs or has finished.

| Argument | Type | Meaning |
|---|---|---|
| `job_id` | string | Your name for the job, for the other tools. Must be new for this server process, across all tenants; cancelling a job doesn't free its ID. It isn't written to the Pod. |
| `tenant_id` | string | Name of an existing Tenant. Becomes part of the Pod name. |
| `image` | string | Container image. Its own entrypoint runs; you can't pass a command, arguments or environment variables. |
| `trigger_source` | string | Accepted but not acted on. `list_active_agents` shows it again. The job always starts right away. |
| `ttl` | number | Accepted but not acted on. A value below 0 is rejected. Use `0`. |

Example arguments:

```json
{
  "job_id": "summarise-42",
  "tenant_id": "tenant-a",
  "image": "registry.example.com/summariser:v1.0.0",
  "trigger_source": "manual",
  "ttl": 0
}
```

Result:

```
Job "summarise-42" scheduled successfully.
```

Common errors:

| Error contains | Cause |
|---|---|
| `pods "muto-tenant-a-worker" already exists` | The tenant's previous Pod is still there. See [Run the next job](#run-the-next-job). |
| `job "summarise-42" already scheduled` | This server has already used the ID. Choose another one. |
| `tenant "...": ... not found` | No Tenant with that name exists. |
| `is not allowed on this server`, `not from an allowed registry` | The server's [allow-lists](#access) exclude the tenant or image. |
| `namespaces "..." not found` | The namespace in `MUTO_NAMESPACE` doesn't exist. |

An image that can't be pulled gives no error: the job stays `Running`. Check the Pod with `kubectl describe pod`.

---

## get_job_status

Example result:

```json
{
  "Phase": "Running",
  "ActiveAgents": 0,
  "StartedAt": null,
  "CompletedAt": null
}
```

Only `Phase` is filled in. `ActiveAgents` is always `0`, and the timestamps are always `null`.

| Phase | Meaning |
|---|---|
| `Running` | The Pod was created. It may still be waiting, for example for its image. |
| `Succeeded` | The Pod finished successfully. |
| `Failed` | The Pod failed, or it was deleted before its result was recorded and without cancelling this job, for example by cancelling an older job of the tenant. |
| `Terminating` | The job was cancelled. It keeps this phase, also after the Pod is gone. |

The server checks the Pod every 5 seconds. A job has no maximum run time and isn't retried. The status has no reason for a failure; look at the [agent's output](#read-the-output).

---

## cancel_job

Deletes the job's Pod, and with it the logs. The Pod gets the usual 30 seconds to stop. Works for running and finished jobs.

```
Job "summarise-42" cancelled successfully.
```

!!! warning "Can delete another job's Pod"
    All jobs of a tenant use the same Pod name, also those started by other sessions and users, and `cancel_job` deletes by name. If your job's Pod has been replaced since, the new Pod is deleted, even if it is running, your job finished long ago, or the call returns an error. [Check the Pod](#check-that-the-pod-is-yours) before each call.

Cancelling a job a second time returns `cancel_job failed: invalid transition: Terminating + Cancelled`.

---

## list_active_agents

Returns the tenant's jobs that this server started and that are `Running` or `Terminating`. Cancelled jobs stay in the list until the server stops. Without any, the result is `null`.

```json
[
  {
    "ID": "summarise-42",
    "TenantID": "tenant-a",
    "Spec": {
      "TenantRef": "tenant-a",
      "Trigger": { "Type": "event", "Source": "manual" },
      "Agents": [
        {
          "Role": "worker",
          "Image": "registry.example.com/summariser:v1.0.0",
          "Command": "",
          "MaxReplicas": 1
        }
      ],
      "MessageBus": { "Topic": "tenant.tenant-a.summarise-42", "Type": "" },
      "TTLAfterCompletion": 0,
      "Name": "",
      "Namespace": "",
      "Labels": null,
      "JobID": "",
      "JobUID": ""
    },
    "Status": {
      "Phase": "Running",
      "ActiveAgents": 0,
      "StartedAt": null,
      "CompletedAt": null
    }
  }
]
```

The trigger type is always `event`, and has no effect. The topic is shown here only: the agent doesn't receive it.

---

## describe_tenant

Returns the number of jobs `list_active_agents` would return, including cancelled ones:

```json
{
  "tenantId": "tenant-a",
  "activeJobs": 1,
  "note": "For isolation tier and bus config, check the Tenant CR: kubectl get tenant tenant-a"
}
```

It doesn't read the Tenant, so the result is no proof that the Tenant exists or is ready. For that, use `kubectl`:

```bash
kubectl get tenant tenant-a -o yaml
```

---

## Working with Jobs

The commands use the tenant `tenant-a` and the default namespace.

### Check that the Pod is yours

Right after you schedule a job, note the UID of its Pod:

```bash
kubectl get pod muto-tenant-a-worker -n default -o jsonpath='{.metadata.uid}'
```

Run the command again before you cancel the job or delete the Pod:

- **Same UID**: it is your job's Pod.
- **`NotFound`**: the Pod is gone. There is nothing to cancel.
- **Another UID**: the Pod belongs to another job, which may be running. Don't cancel yours, and ask whoever else uses the tenant.

### Read the output

No tool returns logs. Read them before you cancel the job or delete its Pod:

```bash
kubectl logs muto-tenant-a-worker -n default
```

### Run the next job

1. Wait until `get_job_status` returns `Succeeded` or `Failed`, and read the output.
2. [Check that the Pod is yours](#check-that-the-pod-is-yours), then remove it with `cancel_job`. If the server was restarted since and no longer knows the job, delete the Pod yourself. **This stops the agent if it is still running**, so only do it if the UID is the one you noted, or you are sure that nobody else needs the Pod:

    ```bash
    kubectl delete pod muto-tenant-a-worker -n default
    ```

3. Call `schedule_agent_job` with a new `job_id`. If it fails with `already exists`, the old Pod may still be stopping: try again after 30 seconds. If it still fails, check the UID; someone else may have started an agent for the tenant.

### Find the Pods

Pods of `AgentJob`s can have the same tenant and role, but they also have the label `muto.io/job`:

```bash
kubectl get pods -n default -l 'muto.io/tenant=tenant-a,muto.io/role=worker,!muto.io/job'
```

---

## Related Documentation

- [Scheduling Agent Jobs](../usage/scheduling-agent-jobs.md) - jobs run by the operator
- [CRD Types](./crd-types.md) - every field of `Tenant`, `AgentJob` and `AgentFleet`
- [Message API](./message-api.md) - topics and what agents receive
