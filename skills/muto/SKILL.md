---
name: muto
description: Start and manage single agents on Kubernetes through the Muto MCP server. Use when the user asks to run or schedule an agent with Muto, check the status of its job, read its output, or cancel it.
---

# Muto Agent Scheduler

Use the tools of the `muto` MCP server to start and manage agents. The server creates Kubernetes Pods directly. It doesn't create `AgentJob` resources, doesn't support Cloud Foundry, and only knows the jobs started since it was launched.

**One agent per tenant at a time**: the Pod is always named `muto-<tenant_id>-worker`, and stays after the agent has finished. The next job for the tenant fails with `already exists` until that Pod is deleted.

For several agents in one job, a message bus topic, or automatic cleanup, create an `AgentJob` with `kubectl` instead: see [Scheduling Agent Jobs](https://github.com/muto-io/muto/blob/main/docs/usage/scheduling-agent-jobs.md).

## Standard Workflow

1. **Schedule the job** - call `schedule_agent_job` with a new job ID.
2. **Record the Pod's UID** - right after the call succeeds, run the command in [Check the Pod](#check-the-pod) and remember the UID together with the job ID.
3. **Poll the status** - call `get_job_status` every 5–10 seconds until `Phase` is `Succeeded`, `Failed` or `Terminating`. `Terminating` means that the job was cancelled, and never changes again. A job has no maximum run time: if it stays `Running` for longer than expected, check the Pod with `kubectl describe pod`, for example for an image that can't be pulled.
4. **Read the output** - no tool returns logs. [Check the Pod](#check-the-pod), then use `kubectl logs muto-<tenant_id>-worker -n <namespace>`.
5. **Remove the Pod** - before scheduling the tenant's next job, [check the Pod](#check-the-pod) again, and call `cancel_job` only if the UID is unchanged. This also applies to a finished job. It deletes the logs, so ask the user first if they may still need them.

`<namespace>` is the server's `MUTO_NAMESPACE`, by default `default`, not the Tenant's namespace. In Claude Code, `claude mcp get muto` shows the variable under `Environment` if it is set there. If you can't tell, ask the user.

### Check the Pod

Other sessions and users can start agents for the same tenant, and their Pod has the same name. `cancel_job` deletes whatever Pod has that name, even if your job finished long ago. So read the UID before **every** `cancel_job`:

```bash
kubectl get pod muto-<tenant_id>-worker -n <namespace> -o jsonpath='{.metadata.uid}'
```

| Result | What to do |
|---|---|
| The UID you recorded for this job | It is your Pod: go on |
| `NotFound` | The Pod is gone: don't call `cancel_job`, there is nothing to remove |
| Another UID, or you recorded none | Treat it as someone else's Pod, which may be running: don't call `cancel_job` or delete it. Stop and ask the user |
| Any other error | You don't know whose Pod it is: don't call `cancel_job`. Tell the user |

## Tools

### `schedule_agent_job`

All parameters are required.

| Parameter | Type | Description |
|---|---|---|
| `job_id` | string | New for this server, across all tenants. Can't be reused, even after `cancel_job` |
| `tenant_id` | string | Name of an existing Tenant. The server may be limited to some tenants and image registries |
| `image` | string | Container image. Its entrypoint runs; a command, arguments or environment can't be set |
| `trigger_source` | string | Accepted but not acted on. Use `manual` |
| `ttl` | number | Accepted but not acted on: nothing is cleaned up. Use `0` |

```json
{
  "job_id": "my-analysis-1",
  "tenant_id": "acme",
  "image": "ghcr.io/acme/worker:v1.0.0",
  "trigger_source": "manual",
  "ttl": 0
}
```

The job starts right away. There is no scheduling for later, and no retry.

### `get_job_status`

Takes `job_id`. Returns JSON; only `Phase` is filled in. Ignore `ActiveAgents` (always 0), `StartedAt` and `CompletedAt` (always null).

### `cancel_job`

Takes `job_id`. Deletes the Pod named `muto-<tenant_id>-worker`, running or finished, even if it now belongs to a newer job or another session, and even if the call returns an error.

Always [check the Pod](#check-the-pod) first. Never cancel a job twice.

### `list_active_agents`

Takes `tenant_id`. Lists the tenant's jobs in phase `Running` or `Terminating` that this server started. Returns `null` if there are none. Cancelled jobs stay in the list.

### `describe_tenant`

Takes `tenant_id`. Returns `tenantId`, `activeJobs` (the length of the list above) and a `note`. It doesn't read the Tenant: to see whether it exists and is ready, use `kubectl get tenant <tenant_id> -o yaml`.

## Phases

| Phase | Meaning |
|---|---|
| Running | The Pod was created; it may still be waiting for its image |
| Succeeded | The agent finished successfully |
| Failed | The agent failed, or its Pod was deleted from outside. The tenant's Pod may now be someone else's: [check it](#check-the-pod) |
| Terminating | The job was cancelled. This is its final phase |

## If a Call Fails

| Error contains | What to do |
|---|---|
| `already exists` | A Pod for the tenant is still there. [Check it](#check-the-pod). If its UID is the one you recorded and that job has finished, call `cancel_job` for that job. If you have already cancelled that job, the Pod is stopping, which can take 30 seconds: wait and try again. If the UID differs or you recorded none, stop and ask the user; don't cancel or delete anything |
| `already scheduled` | Choose another `job_id` |
| `job "..." not found` | This server didn't start the job, or was restarted since. Check the Pod with `kubectl` |

## Setup

Build the server with `make build` in a clone of the [repository](https://github.com/muto-io/muto), then register `bin/muto-mcp` as a stdio server. See the [MCP Tools Reference](https://github.com/muto-io/muto/blob/main/docs/api-reference/mcp-tools.md).
