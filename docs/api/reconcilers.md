# Reconcilers Reference

The operator runs three reconcilers, one for each [custom resource](./types.md). Each is a controller-runtime controller that watches only its own kind. They have no settings; see [Reconciler Configuration](../configuration/reconciler-config.md).

## Tenant Reconciler

1. Adds the finalizer `muto.io/tenant-cleanup`.
2. Creates the namespace in `spec.namespace` if it doesn't exist.
3. For `messageBus.type: a2a` with `dedicated: true`, creates an A2A gateway. This fails at present; see [A2A tenants](../api-reference/crd-types.md#a2a-tenants).
4. Sets `status.ready`.

It creates no message broker, RBAC or network policies. On deletion it removes the A2A gateway and leaves the namespace. That removal currently fails too, so [a deleted Tenant needs its finalizer removed by hand](../api-reference/crd-types.md#deletion).

## AgentJob Reconciler

1. Adds the finalizer `muto.io/agentjob-cleanup`.
2. Checks that the Tenant exists and that the job is in its `spec.namespace`.
3. Starts all agents through the platform adapter: Pods on Kubernetes, tasks on Cloud Foundry (`MUTO_PLATFORM`).
4. Checks the agents every 5 seconds until all have finished, then sets the phase to `Succeeded` or `Failed`.
5. Deletes the job and its agents after `ttlAfterCompletion` seconds, if that is set.

It doesn't evaluate `spec.trigger`: `cron` and `event` jobs start right away like `manual` ones. When a job is deleted, the finalizer makes the operator delete its agents first.

[Phases](../api-reference/crd-types.md#status_1) are described in the CRD reference.

## AgentFleet Reconciler

Counts the jobs in `spec.jobRefs` and writes the totals to the status. It runs when the fleet changes, not when a job does, and never changes a job.

## Errors

A failed reconcile is retried with controller-runtime's default backoff. The error is logged, not written to the resource: there are no status conditions, and the operator emits no events for failures.

```bash
kubectl logs -n muto-system deployment/muto-operator -f
kubectl get tenant my-tenant -o yaml
kubectl get agentjob my-job -n agents-my-tenant -o yaml
```

**A job has no phase:** its Tenant doesn't exist, or the job isn't in the Tenant's `spec.namespace`. The log names which.

**A job stays `Pending`:** an agent can't be created, for example because `image` is missing or a role isn't a valid container name. On Cloud Foundry, the app may still be staging.

**A job stays `Running`:** look at its Pods. An image that can't be pulled, for example, doesn't fail the job:

```bash
kubectl get pods -n agents-my-tenant -l muto.io/job=my-job
```

## See Also

- [Architecture: Reconcilers](../architecture/reconcilers.md)
- [Architecture: Agent Lifecycle](../architecture/agent-lifecycle.md)
- [Scheduling Agent Jobs](../usage/scheduling-agent-jobs.md)
