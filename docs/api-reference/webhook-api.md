# Webhook API Reference

Muto has no webhooks: it doesn't call an HTTP endpoint when a job changes state, and it has no Kubernetes admission webhooks. There is no setting that turns either on.

## React to Job State Changes

- **From a script**: wait for the phase with `kubectl wait`, then call your endpoint. See [Monitoring Job Progress](../usage/scheduling-agent-jobs.md#monitoring-job-progress).
- **From a program**: watch `AgentJob` resources with your own controller. See [Example: Custom Reconciler](../usage/examples/custom-reconciler.md).

## Validate Jobs

The API server checks each resource against its [CRD schema](./crd-types.md). It doesn't check that the Tenant exists or that the job is in the Tenant's namespace: such a job is accepted, but no agents are started.

For rules of your own, use a Kubernetes `ValidatingAdmissionPolicy` or a policy engine on the `agentjobs` resource.

## See Also

- [CRD Types](./crd-types.md) - every field of `AgentJob` and `Tenant`
- [Security Configuration](../configuration/tls-security.md) - what Muto does and doesn't do for TLS and RBAC
