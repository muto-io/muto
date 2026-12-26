# API Types Reference

Muto defines three Kubernetes custom resources, all in `muto.io/v1alpha1`. This page shows a minimal example of each; the [CRD Type Reference](../api-reference/crd-types.md) describes every field.

## Tenant

Names a tenant and the namespace its jobs run in. Cluster-scoped.

```yaml
apiVersion: muto.io/v1alpha1
kind: Tenant
metadata:
  name: my-tenant
spec:
  namespace: agents-my-tenant
  isolationTier: shared
  messageBus:
    type: nats
```

- `namespace`: created by the operator if it doesn't exist
- `isolationTier`: `shared` or `dedicated`; required, but not acted on
- `messageBus.type`: `nats`, `kafka` or `a2a`; only `a2a` has an effect

## AgentJob

Runs one or more agents to completion. Lives in its Tenant's `spec.namespace`.

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: example-job
  namespace: agents-my-tenant
spec:
  tenantRef: my-tenant
  trigger:
    type: manual
  agents:
    - role: coordinator
      image: registry.example.com/coordinator:v1.0.0
```

- `tenantRef`: name of the Tenant
- `trigger.type`: `manual`, `cron` or `event`; `cron` and `event` are accepted but not acted on, so every job starts right away
- `agents`: the agents to start, all at once

## AgentFleet

Counts the state of a list of `AgentJob`s in its own namespace.

```yaml
apiVersion: muto.io/v1alpha1
kind: AgentFleet
metadata:
  name: my-fleet
  namespace: agents-my-tenant
spec:
  tenantRef: my-tenant
  jobRefs:
    - example-job
```

- `tenantRef`: name of the Tenant; required, but not acted on
- `jobRefs`: names of the jobs to count

## See Also

- [CRD Type Reference](../api-reference/crd-types.md) - all fields, status and behavior
- [Reconcilers](./reconcilers.md) - what the operator does with each kind
- [OpenAPI schemas](./openapi.yaml)
