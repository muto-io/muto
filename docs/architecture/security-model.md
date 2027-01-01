# Security Model

What Muto's actual tenant-isolation and access-control boundaries are today, and what's on you to add. This is the architectural summary; the authoritative detail (and the exact code/Helm references backing each claim) lives in [Security Configuration](../configuration/tls-security.md) and [Multi-Tenant Setup](../configuration/multi-tenant-setup.md) - this page links to those rather than duplicating their content, so it can't drift out of sync with them again.

## Tenant Isolation

- **Kubernetes**: each `Tenant` names a namespace, which `TenantReconciler` creates if it doesn't exist and labels `muto.io/tenant: <tenant-name>`. Agent pods carry the same label. The operator starts no agents for an `AgentJob` outside its Tenant's namespace. That's the boundary - no RBAC, NetworkPolicy, ResourceQuota, or pod security hardening is created automatically, and nothing stops two Tenants from naming the same namespace. See [Multi-Tenant Setup](../configuration/multi-tenant-setup.md) for what the reconciler actually does and what you have to add yourself.
- **CloudFoundry**: driven by the operator's `CF_ISOLATION_TIER`/`CF_SHARED_ORG` environment variables, for all tenants alike - `dedicated` runs each tenant's agents in its own CF org with a fixed `muto-agents` space; `shared` runs them in the tenant's own space within one shared org. Muto resolves/caches org and space GUIDs; it doesn't create them for you. See [Multi-Tenant Setup](../configuration/multi-tenant-setup.md#cloudfoundry-isolation).
- **`Tenant.spec.isolationTier`** has no effect on either platform. `dedicated` doesn't isolate a tenant any further than `shared`.
- **MCP server**: agents started through `muto-mcp` all run in one namespace, `MUTO_NAMESPACE`, whatever their tenant. The server checks that the Tenant exists, and can be limited to certain tenants and image registries. Quotas and policies in a tenant's namespace don't apply to these agents. See [MCP Tools](../api-reference/mcp-tools.md#limitations).
- **Message bus topics**: not isolated. Starting topics with `tenant.<tenant>.` is a naming convention; the operator passes a job's topic to its agents without adding a prefix or checking it, and nothing in the NATS/Kafka packages rejects a cross-tenant publish/subscribe. Only your bus can enforce it, with an account or server per tenant on NATS, or prefixed ACLs on Kafka. See [Message Bus Topic Isolation](../configuration/multi-tenant-setup.md#message-bus-topic-isolation).

## Access Control

Muto has no authentication or authorization layer of its own - no OIDC integration, no custom auth, no per-tenant user/role provisioning. Access control is entirely whatever the underlying platform already provides:

- **Kubernetes**: standard Kubernetes RBAC governs who can call the K8s API directly (`kubectl`, service account tokens, CI pipelines). Muto doesn't create per-tenant `Role`/`RoleBinding`/`ServiceAccount` objects - if you want tenant users scoped to their own namespace, you author those yourself (examples in [Multi-Tenant Setup](../configuration/multi-tenant-setup.md#what-you-still-have-to-set-up-yourself)). The operator's *own* permissions come from a static Helm-templated `ClusterRole` - see [Security Configuration](../configuration/tls-security.md#kubernetes-rbac) for the exact granted permissions.
- **Creating jobs means running containers**: whoever may create `AgentJob`s in a tenant's namespace can run any image there, with the permissions of the namespace's `default` ServiceAccount. On CloudFoundry, they can run any command in the tenant's space. Muto doesn't restrict images; use an admission policy for that.
- **Creating Tenants is an administrator's job**: a Tenant can name any namespace, including an existing one.
- **CloudFoundry**: standard CF space roles (`SpaceManager`, `SpaceDeveloper`, etc.) via `cf set-space-role` - ordinary CF administration, not something Muto manages. The operator uses one CF account for all tenants.
- **MCP server**: no access control of its own. Whoever can use the client acts with the server's Kubernetes permissions, within its allow-lists. See [Access](../api-reference/mcp-tools.md#access).
- **No audit trail**: Muto doesn't emit structured audit events (who did what, when). The operator's own structured logs (`MUTO_LOG_FORMAT`/`MUTO_LOG_LEVEL`, see [Environment Variables](../configuration/environment-variables.md)) record its own reconcile activity, not user-attributed access; for actual K8s API audit records, use the Kubernetes API server's own audit log.

## Encryption in Transit

- Kubernetes API traffic (`kubectl`, the operator's own client-go calls) gets whatever TLS `kube-apiserver` already terminates - unrelated to Muto, works the same with or without it installed.
- CloudFoundry API traffic gets whatever TLS the `CF_API_URL` endpoint provides; there's no app-level TLS configuration in the CF adapter.
- Muto itself ships no TLS or mTLS of its own, no admission webhooks, and no cert-manager integration. See [Security Configuration](../configuration/tls-security.md#known-limitations) for the full list and what to use instead (service mesh, ingress-level TLS termination, NetworkPolicy).
- The operator and the MCP server don't connect to a message bus; your agents do. Muto's optional Go packages for NATS and Kafka have no TLS settings, so agents that need TLS should use a client library directly. See [Message Bus Setup](../configuration/message-bus-setup.md#using-mutos-go-packages-in-an-agent).

## Secrets

- CF credentials (`CF_API_URL`/`CF_USERNAME`/`CF_PASSWORD`) are plain environment variables with no built-in Vault/CredHub integration - see [Security Configuration](../configuration/tls-security.md#secrets) for sourcing them from a Kubernetes `Secret`.
- An `AgentJob` can't reference Secrets. Don't put credentials in its fields, such as `command`: everyone who can read the job can read them.
- Agents of tenants with `messageBus.type: a2a` read a token from the Secret `muto-a2a-token` in their namespace. You have to create it: the operator's code for generating it doesn't work at present (see [A2A gateway](../configuration/multi-tenant-setup.md#a2a-gateway)). Muto doesn't rotate it.

## Pod Security

Agent pods get no `securityContext` from Muto - no `runAsNonRoot`, no dropped capabilities, no read-only root filesystem. They also get no resource limits, and the token of the namespace's `default` ServiceAccount is mounted as Kubernetes does by default. If you need Pod Security Standards enforced, apply them at the cluster level (the built-in `PodSecurity` admission controller, or a policy engine like Kyverno/OPA Gatekeeper) - Muto doesn't set or require any particular security posture on the pods it creates.

An `AgentJob` can't set a `securityContext` either. The `restricted` Pod Security Standard therefore rejects agent pods, and their jobs stay `Pending`, unless a policy engine adds the missing fields. The `baseline` standard accepts them.

## What's Not Here

Muto has no automatic resource quotas, network policies, OIDC/SSO integration, CredHub integration, audit logging, or secret rotation. If your deployment needs any of these, they come from the platform (Kubernetes/CloudFoundry) and your own manifests/policies, not from Muto. [Multi-Tenant Setup](../configuration/multi-tenant-setup.md#what-you-still-have-to-set-up-yourself) has concrete examples for the Kubernetes ones.

## Next Steps

- [Security and Compliance](../operations/security-compliance.md) - threats, hardening checklists and framework mapping
- [Security Configuration](../configuration/tls-security.md) - RBAC detail, metrics exposure, secrets, known limitations
- [Multi-Tenant Setup](../configuration/multi-tenant-setup.md) - what the `Tenant` CRD provisions and what you add yourself
- [Platform Design](./platform-design.md) - how agents run on each platform
- [Agent Lifecycle](./agent-lifecycle.md) - state transitions
- [Messaging](./messaging.md) - topic names and their limits
