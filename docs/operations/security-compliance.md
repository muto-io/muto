# Security and Compliance

How to run Muto where security reviews and audits matter.

!!! warning "Muto is not certified"
    Muto has no HIPAA, SOC 2, PCI DSS or GDPR certification, and using it doesn't make a system compliant. This page shows which controls exist, which come from the platform and which you have to add. Your auditor decides what is enough.

## Trust Boundaries and Threats

| Who or what | Can do | Treat as |
|---|---|---|
| Cluster or CF administrator | Everything | Fully trusted |
| Whoever may create a `Tenant` | Point a tenant at any namespace, including an existing one | Administrator |
| Whoever may create an `AgentJob` | Run any image as the namespace's `default` ServiceAccount, or any command in the tenant's CF space | Code execution in that tenant |
| The operator | Manage Pods and namespaces cluster-wide ([permissions](../configuration/tls-security.md#kubernetes-rbac)) | A privileged component |
| Agents | Whatever their image, ServiceAccount and network allow | Untrusted unless you built them |
| MCP server users | Act with the server's permissions, for any tenant ID | Administrator |

The [Security Model](../architecture/security-model.md) describes these boundaries in more detail.

## Multi-Tenancy

On Kubernetes, a tenant is a namespace and a label. On Cloud Foundry, it is an org or a space. Muto adds nothing else, so check each of these:

| Cross-tenant risk | Why it is possible | What stops it |
|---|---|---|
| Reaching another tenant's agents over the network | Muto creates no NetworkPolicy | A [NetworkPolicy](../configuration/multi-tenant-setup.md#what-you-still-have-to-set-up-yourself) per namespace, or CF security groups |
| Reading or writing another tenant's messages | A job's topic is passed on unchecked | [Accounts or ACLs on the bus](../configuration/multi-tenant-setup.md#message-bus-topic-isolation) |
| Using up the cluster for everyone | Agent Pods get no requests or limits | `ResourceQuota` with `LimitRange`, or CF org and space quotas |
| Two tenants in one namespace | The operator accepts it | Only administrators create Tenants |
| Agents started over MCP | They all run in one namespace | [Don't share an MCP server between tenants](../api-reference/mcp-tools.md#limitations) |
| Breaking out of a container | Muto sets no `securityContext` | Pod security admission, and separate nodes or clusters for tenants who don't trust each other |

`isolationTier` on a `Tenant` changes none of this.

## Data Protection

**What Muto stores.** `Tenant`, `AgentJob` and `AgentFleet` resources in the Kubernetes API, including commands, topics and which agents succeeded or failed. It stores no agent input or output. Treat these fields as readable by anyone with `get` on the resource, and put no personal data or credentials in them.

**Encryption in transit.** Muto has no TLS of its own. The Kubernetes and CF APIs use their own TLS. For anything else, such as traffic between agents, the bus and the metrics endpoint, use a service mesh or restrict the network. See [Security Configuration](../configuration/tls-security.md).

**Encryption at rest.** Comes from the platform: [encrypt Secrets and resources in etcd](https://kubernetes.io/docs/tasks/administer-cluster/encrypt-data/), and encrypt the storage, databases and bus your agents write to.

**Secrets.** CF credentials are environment variables. [Keep them in a `Secret`](../configuration/tls-security.md#secrets) and rotate them yourself. An `AgentJob` can't reference a Secret.

**Data residency.** Data is where your cluster, CF foundation, storage and bus are. The operator sends traces and metrics to an outside collector only if you set `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` or `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT`. Metrics and logs name tenants.

**Backup and recovery.** Follow [Backup and Recovery](./backup-recovery.md). Backups can contain the CF password in the Helm values, so encrypt them and limit who reads them.

## Audit and Logging

Muto records no audit events: nothing says who created or changed a job.

- **Who did what:** turn on [Kubernetes API audit logging](https://kubernetes.io/docs/tasks/debug/debug-cluster/audit/) for `muto.io` resources, or use CF audit events (`cf curl /v3/audit_events`).
- **What the operator did:** its structured logs (`MUTO_LOG_FORMAT=json`). Ship them off the cluster.
- **What agents did:** their logs disappear with the Pods, so collect them.
- **Retention:** set it in your log store to what your rules require. Muto keeps nothing itself, and jobs with `ttlAfterCompletion` are deleted.
- **Change tracking:** keep Tenant and job manifests and Helm values in version control, and let a pipeline apply them.

This rule records changes to Muto resources. Add it to your audit policy: on its own, it turns off auditing of everything else.

```yaml
apiVersion: audit.k8s.io/v1
kind: Policy
rules:
  - level: RequestResponse
    verbs: ["create", "update", "patch", "delete", "deletecollection"]
    resources:
      - group: muto.io
```

It is a file for the API server (`--audit-policy-file`), not something to `kubectl apply`. Managed clusters usually have their own audit setting.

## Hardening Checklists

### Kubernetes

- [ ] Only administrators can create or change `Tenant` resources
- [ ] One namespace per tenant, with RBAC for its users
- [ ] A `ResourceQuota`, `LimitRange` and `NetworkPolicy` in each tenant namespace
- [ ] Pod Security `baseline` enforced on tenant namespaces
- [ ] An admission policy that limits which images jobs can run
- [ ] The `default` ServiceAccount of tenant namespaces has no extra permissions
- [ ] The metrics port is [restricted](../configuration/tls-security.md#metrics-endpoint-exposure)
- [ ] The operator image is pinned to a version, not `latest`
- [ ] API audit logging and log collection are on

```bash
kubectl label namespace tenant-acme pod-security.kubernetes.io/enforce=baseline
```

Don't use `restricted`: it [rejects agent Pods](../architecture/security-model.md#pod-security) unless a policy engine adds the missing fields.

The chart sets no `securityContext` on the operator. The image already runs as non-root. To drop the rest:

```bash
kubectl patch deployment muto-operator -n muto-system --patch '
spec:
  template:
    spec:
      containers:
        - name: muto-operator
          securityContext:
            runAsNonRoot: true
            allowPrivilegeEscalation: false
            capabilities:
              drop: ["ALL"]
'
```

A `helm upgrade` can undo the patch, so check it afterwards.

### Cloud Foundry

- [ ] One org (`dedicated`) or space (`shared`) per tenant, with its own roles and quota
- [ ] The operator's CF account has only the roles it needs, and is used by nothing else
- [ ] Its password is rotated and not written into manifests
- [ ] Security groups limit where tasks can connect
- [ ] Only trusted users can create jobs: they run commands in tenant spaces
- [ ] CF audit events and app logs are collected

## Vulnerability Management

The repository runs CodeQL, `govulncheck` and Trivy on every pull request and weekly, see [CI/CD Pipeline](../development/cicd.md#security-workflow-githubworkflowssecurityyml). That covers Muto only. You scan and update your own agent images, the cluster or foundation, and the message bus. Rebuild or upgrade the operator when a fix is released.

## Controls

| Control | Muto | Platform provides | You add |
|---|---|---|---|
| C1 Authentication | None | Kubernetes or CF login | Identity provider, MFA |
| C2 Authorization | Operator `ClusterRole` | RBAC, CF roles | Roles per tenant |
| C3 Tenant separation | Namespace and label, or org or space | Namespaces, orgs, spaces | Quotas, network rules, bus ACLs |
| C4 Encryption in transit | None | API TLS | Service mesh or TLS in agents |
| C5 Encryption at rest | None | etcd and storage encryption | Turning it on, key handling |
| C6 Secret handling | Reads CF credentials from the environment | `Secret` objects | Secret manager, rotation |
| C7 Audit trail | None | API audit log, CF audit events | Policy, retention, review |
| C8 Logging and monitoring | Structured logs, metrics, traces | Log transport | Collection, alerts |
| C9 Workload hardening | Non-root operator image | Pod security admission | Image policy, `securityContext` by policy |
| C10 Vulnerability management | Scans in CI | Platform patches | Agent image scans, upgrades |
| C11 Backup and recovery | Stores only its resources | etcd snapshots | Backups, restore drills |
| C12 Data lifecycle | `ttlAfterCompletion` deletes jobs | - | Retention and erasure in your own stores |

## Framework Mapping

A starting point for a gap analysis, not a complete list of any framework's requirements. Organizational requirements such as risk assessment, training, contracts and incident response are outside this table.

| Framework | Topic | Rows |
|---|---|---|
| HIPAA Security Rule | Access control, person authentication | C1, C2, C3 |
| | Transmission security, encryption | C4, C5 |
| | Audit controls | C7, C8 |
| | Contingency plan | C11 |
| SOC 2 (Trust Services Criteria) | Logical access (CC6) | C1, C2, C3, C6 |
| | System operations and monitoring (CC7) | C7, C8, C10 |
| | Change management (CC8) | C9, C10, and change tracking above |
| | Availability | C11 |
| PCI DSS | Network security, secure configuration | C3, C9 |
| | Protecting stored and transmitted account data | C4, C5, C6 |
| | Secure software, vulnerability testing | C10 |
| | Access restriction, authentication | C1, C2 |
| | Logging and monitoring | C7, C8 |
| GDPR | Security of processing (Art. 32) | C3, C4, C5, C11 |
| | Storage limitation and erasure (Art. 5, 17) | C12 |
| | Transfers outside the EU (Chapter V) | Data residency above |

## Next Steps

- [Security Model](../architecture/security-model.md)
- [Multi-Tenant Setup](../configuration/multi-tenant-setup.md)
- [Production Checklist](../deployment/production-checklist.md)
