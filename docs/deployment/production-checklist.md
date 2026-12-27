# Production Deployment Checklist

Complete this checklist before deploying Muto to production.

Muto has no release yet, and its API version is `v1alpha1`. Read [Is Muto production-ready?](../operations/faqs.md#is-muto-production-ready) first.

## Pre-Deployment Planning

### Requirements

- [ ] Define service level objectives (SLOs)
    - Job success rate: __ %
    - Maximum time until a job starts: __ s
- [ ] Define RTO (Recovery Time Objective): __ hours
- [ ] Define RPO (Recovery Point Objective): __ hours
- [ ] Document expected peak load (jobs/min, agents running at the same time): __
- [ ] Check that your agents fit [what a job can't set](../usage/scheduling-agent-jobs.md#what-a-job-cant-set): no environment variables, volumes, timeouts, retries or schedules

### Capacity Planning

- [ ] Calculate the resources your agents need
    - Total CPU needed: __
    - Total memory needed: __
- [ ] Plan log storage: __ GB
- [ ] Plan storage for the agents' output, outside of Muto: __ GB

### Team Preparation

- [ ] Assign a platform owner
- [ ] Set up an on-call rotation
- [ ] Train the team on [Muto's architecture](../architecture/overview.md)
- [ ] Prepare runbooks from [Troubleshooting](../operations/troubleshooting.md) and [Backup and Recovery](../operations/backup-recovery.md)

## Infrastructure Readiness

### Both Platforms

- [ ] Kubernetes 1.24 or later is available for Muto's resources. The operator needs it on CloudFoundry too
- [ ] You have cluster-admin access for the installation (`kubectl auth can-i '*' '*' --all-namespaces`)
- [ ] The operator's image is available to the platform, with a pinned tag instead of `latest`

### Kubernetes Only

- [ ] The network plugin enforces network policies, if you want to use them
- [ ] Nodes can pull the images of your agents; for private registries, each tenant namespace has a pull secret on its `default` ServiceAccount
- [ ] The Pod Security Standard of the tenants' namespaces is `baseline` or `privileged`; [`restricted` rejects agent Pods](../architecture/security-model.md#pod-security)

### CloudFoundry Only

- [ ] CloudFoundry API v3 is accessible from the operator
- [ ] The [orgs and spaces](../configuration/multi-tenant-setup.md#cloudfoundry-isolation) of all tenants exist; the operator doesn't create them
- [ ] The operator's CF account has Space Developer in each of these spaces
- [ ] Binary buildpack is available for the operator
- [ ] Docker apps are enabled (`cf enable-feature-flag diego_docker`), if Muto should push the agents' images

## Message Bus

Only if your agents exchange messages. Muto neither runs a bus nor connects to one.

- [ ] Bus is deployed with high availability (3 or more nodes)
- [ ] Persistence and replication are configured
- [ ] Authentication and TLS are configured, and your agents support them
- [ ] [Tenants are separated on the bus](../configuration/multi-tenant-setup.md#message-bus-topic-isolation); Muto doesn't do this
- [ ] Bus is monitored and backed up with its own tools
- [ ] Failure of a node is tested

## Tenants

- [ ] Each tenant has a `Tenant` resource with its own namespace, and `status.ready` is `true`
- [ ] No Tenant has `messageBus.type: a2a` together with `dedicated: true`: it [can block all other Tenants](../configuration/multi-tenant-setup.md#a2a-gateway)
- [ ] For each tenant namespace, you have set up [what Muto doesn't](../configuration/multi-tenant-setup.md#what-you-still-have-to-set-up-yourself):
    - [ ] `ResourceQuota`, and a `LimitRange` with default requests
    - [ ] Network policies
    - [ ] Roles for the tenant's users
- [ ] The team knows that [deleting a Tenant](../api-reference/crd-types.md#deletion) needs a manual step

## Security Configuration

### Access

- [ ] Only administrators can create or change Tenants
- [ ] You know who can create `AgentJob`s in each namespace: they can run any image there
- [ ] The `default` ServiceAccount of tenant namespaces has no unneeded permissions
- [ ] The operator's [permissions](../configuration/tls-security.md#kubernetes-rbac) are reviewed
- [ ] The Kubernetes audit log is on; Muto writes none

### Network

- [ ] Access to the operator's metrics port is restricted; it has [no authentication or TLS](../configuration/tls-security.md#metrics-endpoint-exposure)
- [ ] Outgoing connections of agents are limited to what they need
- [ ] The operator isn't exposed outside the cluster; it needs no Ingress, route or load balancer

### Data and Secrets

- [ ] CloudFoundry credentials for the operator are handled as described in [Secrets](../configuration/tls-security.md#secrets)
- [ ] No credentials in `AgentJob`s or images
- [ ] etcd is encrypted at rest, if your requirements ask for it
- [ ] Access tokens and passwords are rotated

### Images

- [ ] Operator and agent images are scanned for vulnerabilities
- [ ] Agent images use fixed tags or digests
- [ ] An admission policy restricts the allowed registries, if you need that

## Monitoring and Observability

### Metrics

- [ ] Prometheus scrapes the operator (`:8080/metrics`), for example with `metrics.serviceMonitor.enabled`
- [ ] Dashboard is installed, for example with `metrics.grafanaDashboard.enabled`
- [ ] Resource usage of operator and agent Pods is collected

### Logging

- [ ] Logs of the operator and of the agents are collected. Agent logs are deleted with their job
    - [ ] Tool: __
    - [ ] Retention: __ days
- [ ] The collector parses the operator's JSON lines
- [ ] Your agents don't log sensitive data

### Distributed Tracing

- [ ] Set `OTEL_EXPORTER_OTLP_ENDPOINT` if you want tracing enabled (off by default)
- [ ] `OTEL_SERVICE_NAME` and other standard `OTEL_*` variables set to match your environment, if applicable

### Alerting

- [ ] Alerts are installed, for example with `metrics.prometheusRule.enabled`, and their thresholds fit your workload:
    - [ ] Operator down or restarting. The chart has **no alert** for this, and its `MutoNoReconciliationActivity` doesn't fire when the operator is gone. Add [`MutoOperatorDown` and `MutoOperatorRestarting`](../operations/monitoring-observability.md#alerting) yourself
    - [ ] High reconcile error rate
    - [ ] High job failure rate
    - [ ] Jobs that run for too long; Muto doesn't stop them. `MutoJobQueueBacklogGrowing` also fires if a tenant always has some job running
- [ ] Alerts reach the on-call engineers, and this is tested

## High Availability

### Kubernetes

- [ ] `replicaCount` is 2 or more; one replica leads and the others stand by
- [ ] Replicas run on different nodes, using `affinity` in the Helm values
- [ ] Failover is tested by deleting the leader's Pod

### CloudFoundry

- [ ] Operator app has exactly 1 instance (leader election is off on CloudFoundry)
- [ ] Health check type is `process`, as in `deploy/cf/manifest.yml`. An `http` check fails

### Agents

- [ ] Your agents are safe to run twice; a job whose agent is lost has to be [submitted again](../usage/scheduling-agent-jobs.md#retries)
- [ ] You know how to [maintain nodes](../operations/backup-recovery.md#node-maintenance-or-failure) without ending running agents

## Backup and Disaster Recovery

- [ ] Helm values and Tenant manifests are in version control
- [ ] [Backup of the Muto resources](../operations/backup-recovery.md) is automated
    - [ ] Frequency: __
    - [ ] Retention: __ days
    - [ ] Location outside the cluster: __
    - [ ] Encrypted, with restricted access
- [ ] Your additions to the tenant namespaces are backed up
- [ ] Alert on failed backups
- [ ] [Restore](../operations/backup-recovery.md#restore-drill) is tested on a test cluster
    - [ ] Date: __
    - [ ] Duration: __
- [ ] The team knows that restoring an `AgentJob` runs it again

## Performance

- [ ] [Load test](../operations/performance-tuning.md#load-testing) with your own agent images on a test cluster
    - [ ] Target load: __ jobs/min
    - [ ] Reached: __ jobs/min
- [ ] Operator's memory limit has room above the highest usage
- [ ] Operator's CPU limit doesn't throttle it under load
- [ ] Jobs set `ttlAfterCompletion`, so that finished ones are deleted

## Testing in Staging

- [ ] A [test job](./kubernetes/install.md#test-basic-job-scheduling) succeeds
- [ ] One real job of each tenant succeeds
- [ ] A failing agent is reported and alerted on
- [ ] A user of one tenant can't access another tenant's namespace

Don't run Muto's own integration test suites against a production cluster: they create and delete Tenants and namespaces.

## Go-Live Preparation

- [ ] Installation steps and Helm values are documented
- [ ] Rollback is documented and tested (`helm rollback muto-operator <revision> -n muto-system`)
- [ ] Go-live window is scheduled, and stakeholders are notified
- [ ] On-call team is on standby

## Post-Deployment

### First Hour

- [ ] Operator Pods or app instance are running
- [ ] Health checks pass
- [ ] Metrics and logs arrive
- [ ] Tenants are ready
- [ ] Test job succeeds

### First Week

- [ ] Errors and alerts are reviewed
- [ ] Resource limits are adjusted to the real usage
- [ ] Issues are resolved or tracked
- [ ] Runbooks are updated with the findings

## Sign-Off

| Role | Name | Date | Signature |
|------|------|------|-----------|
| Engineering Lead | _____________ | _______ | __________ |
| Operations Lead | _____________ | _______ | __________ |
| Security Lead | _____________ | _______ | __________ |
| Product Lead | _____________ | _______ | __________ |

---

**Deployment Date:** __________

**Deployed By:** __________

**Approved By:** __________
