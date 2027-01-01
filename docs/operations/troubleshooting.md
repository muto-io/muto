# Troubleshooting Guide

Common issues in Muto deployments and how to diagnose and resolve them.

The commands assume the release `muto-operator` in the namespace `muto-system`. Some need `jq`.

## Diagnostic Workflow

```bash
# 1. Is the operator running?
kubectl get pods -n muto-system

# 2. Are the Tenants ready?
kubectl get tenants -o custom-columns=NAME:.metadata.name,NAMESPACE:.spec.namespace,READY:.status.ready

# 3. In which phase are the jobs?
kubectl get agentjobs -A

# 4. What does the operator report?
kubectl logs -n muto-system deployment/muto-operator --tail=-1 | grep '"level":"error"'

# 5. What happens to a job's agents?
kubectl describe pods -n <tenant-namespace> -l muto.io/job=<job-name>
```

A job's status contains no error messages, and the operator emits no events for its resources. Errors of the operator are in its log, errors of agents in their Pods.

With several operator replicas, only the leader logs reconcile errors. To see the logs of all replicas:

```bash
kubectl logs -n muto-system -l app.kubernetes.io/name=muto --prefix --tail=-1
```

## Operator Issues

### Operator Pod Not Starting

```bash
kubectl get pods -n muto-system
kubectl describe pods -n muto-system -l app.kubernetes.io/name=muto

# If the container has restarted
kubectl logs -n muto-system deployment/muto-operator --previous
```

**`ImagePullBackOff`**

Check the image that the Deployment uses:

```bash
kubectl get deployment muto-operator -n muto-system \
  -o jsonpath='{.spec.template.spec.containers[0].image}{"\n"}'
```

The tag must exist in the registry; there are no version tags such as `v0.1.0` yet. For a private registry, the chart needs `imagePullSecrets`: see [Create Image Pull Secrets](../deployment/kubernetes/install.md#step-2-create-image-pull-secrets-if-using-private-registry).

**`Pending`**

No node has room for the Pod. The events in the output of `kubectl describe` say what is missing.

**`CrashLoopBackOff`**

| Message in the log | Cause |
|---|---|
| `invalid logging configuration` | `MUTO_LOG_LEVEL` or `MUTO_LOG_FORMAT` has an [unknown value](../configuration/environment-variables.md#muto_log_level) |
| `unknown MUTO_PLATFORM value` | Must be `k8s` or `cf` |
| `unable to create CF client` | With `MUTO_PLATFORM=cf`: a CF variable is missing or `CF_API_URL` is wrong, or the CF API can't be reached. Wrong credentials may only show up as errors when a job starts |
| `unable to load kubeconfig` | The operator runs outside a cluster and has no kubeconfig |

If the last state of the container is `OOMKilled`, [raise the memory limit](#operator-uses-too-much-memory).

The operator is configured only through environment variables, which the chart sets from your Helm values. To see them:

```bash
kubectl set env deployment/muto-operator -n muto-system --list   # Secret values show as references
```

Correct a wrong value in your `values.yaml`, and [upgrade the release](../deployment/kubernetes/install.md#upgrade-muto).

### Operator Running but Nothing Happens

Check that one replica is the leader. The holder must be a Pod that is running:

```bash
kubectl get lease muto-operator.muto.io -n muto-system -o jsonpath='{.spec.holderIdentity}{"\n"}'
```

If Tenants don't become ready but jobs of existing Tenants run, see [Tenants don't become ready](#tenant-is-not-ready).

If the log shows `forbidden`, the operator lacks permissions:

```bash
kubectl auth can-i list agentjobs.muto.io --all-namespaces \
  --as=system:serviceaccount:muto-system:muto-operator
```

The answer must be `yes`. The chart creates the permissions unless `rbac.create` is `false`.

## Tenant Issues

### Tenant Is Not Ready

```bash
kubectl get tenant <tenant-name> -o yaml
kubectl logs -n muto-system deployment/muto-operator --tail=-1 | grep '"controller":"tenant"'
```

- **`spec.messageBus` is missing**: The schema allows this, but the operator can't process such a Tenant. Set `messageBus.type`, for example to `nats`.
- **`messageBus.type` is `a2a` and `dedicated` is `true`**: This doesn't work at present, and **can block all other Tenants**. See [A2A gateway](../configuration/multi-tenant-setup.md#a2a-gateway) for the way out, which includes restarting the operator.

If no Tenant becomes ready, look for one of the second kind:

```bash
kubectl get tenants -o json \
  | jq -r '.items[] | select(.spec.messageBus.type == "a2a" and .spec.messageBus.dedicated) | .metadata.name'
```

### Deleted Tenant Stays in `Terminating`

This happens to every deleted Tenant, because of a known problem with its finalizer. [Remove the finalizer yourself](../api-reference/crd-types.md#deletion).

## Job Issues

### Job Has No Phase

The operator hasn't accepted the job. Its `tenantRef` doesn't exist, or the job isn't in that Tenant's namespace:

```bash
kubectl get agentjobs -A \
  -o custom-columns=NAMESPACE:.metadata.namespace,NAME:.metadata.name,TENANT:.spec.tenantRef,PHASE:.status.phase
kubectl get tenants -o custom-columns=NAME:.metadata.name,NAMESPACE:.spec.namespace
```

If the Tenant is missing, create it. The operator retries by itself, with growing pauses:

```bash
kubectl apply -f - <<EOF
apiVersion: muto.io/v1alpha1
kind: Tenant
metadata:
  name: tenant-a
spec:
  namespace: tenant-a
  isolationTier: shared
  messageBus:
    type: nats
EOF
```

If the job is in the wrong namespace, delete it and create it in the right one; a namespace can't be changed.

If no new job gets a phase, the operator isn't [working](#operator-running-but-nothing-happens).

### Job Stays `Pending`

An agent can't be created. The operator's log says why:

```bash
kubectl logs -n muto-system deployment/muto-operator --tail=-1 | grep '"name":"<job-name>"' | tail -5
```

| Message contains | Cause |
|---|---|
| `exceeded quota` | The `ResourceQuota` of the namespace is used up |
| `failed quota` ... `must specify` | The namespace has a quota on CPU or memory, and Muto sets no requests on agent Pods. Add a [`LimitRange`](../configuration/multi-tenant-setup.md#what-you-still-have-to-set-up-yourself) with defaults |
| `violates PodSecurity` | The namespace enforces the `restricted` standard, which [rejects agent Pods](../architecture/security-model.md#pod-security) |
| `is still terminating` | The Pod of an earlier job with the same name is being deleted. Wait. If it doesn't go away, check whether its [node is lost](./backup-recovery.md#a-lost-node) |
| `already exists with label` | Another job's Pod has the same name. Rename the job or the role |
| `Invalid value` | The job name, tenant name or a role isn't [valid in a Pod](../api-reference/crd-types.md#spec_1) |

For quotas:

```bash
kubectl describe resourcequota -n <tenant-namespace>
```

On Cloud Foundry, a job also stays `Pending` while CF stages the image of a role, and when the tenant's [org or space doesn't exist](../configuration/multi-tenant-setup.md#cloudfoundry-isolation).

### Job Stays `Running`

`Running` means that all agents were created, not that they have started.

```bash
kubectl get pods -n <tenant-namespace> -l muto.io/job=<job-name>
kubectl describe pods -n <tenant-namespace> -l muto.io/job=<job-name>
```

- **`ImagePullBackOff`**: Wrong image, or the namespace's `default` ServiceAccount has no `imagePullSecrets` for a private registry
- **`Pending`**: No node has room
- **`CreateContainerConfigError`**: For a tenant of type `a2a`, the Secret `muto-a2a-token` [is missing](../api-reference/crd-types.md#a2a-tenants)
- **`Running`**: The agent hasn't exited. Look at its log
- **`Terminating`** for more than a minute: The Pod's [node may be lost](./backup-recovery.md#a-lost-node)

A job has no maximum run time, and Muto doesn't stop an agent that hangs. To stop the job, delete it. This also deletes its Pods and their logs, so save the logs first:

```bash
kubectl logs -n <tenant-namespace> -l muto.io/job=<job-name> --prefix --tail=-1 > job.log
```

Check that `job.log` has the output of every agent. If the command reports an error, for example because a container never started, the file can be incomplete. Then save the log of each Pod on its own with `kubectl logs -n <tenant-namespace> <pod-name>`.

When you have the logs you need:

```bash
kubectl delete agentjob <job-name> -n <tenant-namespace>
```

To keep it from happening again, [limit the run time in the agent](../usage/scheduling-agent-jobs.md#timeouts).

### Job Fails

Find the agents that failed, then look at their Pods, which are named `<job>-<role>` or `<job>-<role>-<index>`:

```bash
kubectl get agentjob <job-name> -n <tenant-namespace> -o json | jq '.status.agentResults'
kubectl logs -n <tenant-namespace> <pod-name>
kubectl get pod -n <tenant-namespace> <pod-name> \
  -o jsonpath='{.status.containerStatuses[0].state.terminated}{"\n"}'
```

| Exit code | Usual cause |
|---|---|
| 1 | An error in the agent; see its log |
| 126, 127 | The image's entrypoint can't be run or wasn't found |
| 137 | Killed. With the reason `OOMKilled`, it used more memory than its limit |
| 139 | Segmentation fault |

- **Out of memory**: An `AgentJob` has no resource fields. Raise the default limit in the [`LimitRange`](../usage/best-practices.md#setting-requests-and-limits) of the namespace; it applies to new Pods.
- **The Pod is gone**: An agent whose Pod was deleted or evicted before it finished counts as failed.
- **Missing settings**: Muto passes agents only [a few variables](../configuration/environment-variables.md#injected-into-agent-containers). To see those of a Pod:

    ```bash
    kubectl set env pod/<pod-name> -n <tenant-namespace> --list
    ```

Muto doesn't restart failed agents. To run the job again, see [Retries](../usage/scheduling-agent-jobs.md#retries).

### Deleted Job Stays in `Terminating`

The operator deletes the job's agents first, so it has to be running. Check it, and look in its log for the job's name.

## Message Bus Issues

The operator doesn't connect to a message bus; your agents do. Look for connection errors in the logs of the agents.

```bash
# The topic that the agent received
kubectl get pod <pod-name> -n <tenant-namespace> \
  -o jsonpath='{.spec.containers[0].env[?(@.name=="MUTO_MESSAGEBUS_TOPIC")].value}{"\n"}'

# Can Pods of this namespace reach the bus? Example for NATS in the namespace messaging
kubectl run bus-test -n <tenant-namespace> --rm -it --restart=Never --image=busybox:1.36 \
  -- nc -zv -w 3 nats.messaging 4222

# Network policies that might be in the way
kubectl get networkpolicies -A
```

- **The connection fails**: Check that the bus is running, and the address your agents use. Muto doesn't pass them one.
- **Authentication fails**: Check the credentials in your agents. Muto has no setting for them.
- **Messages don't arrive**: Muto publishes none itself. Check that sender and receiver use the same topic, and that the receiver was ready before the message was sent. With Muto's own Go packages, see [their limits](../configuration/message-bus-setup.md#using-mutos-go-packages-in-an-agent).

## Kubernetes

### `no matches for kind "AgentJob"`

The CRDs aren't installed, or the manifest has the wrong `apiVersion`; only `muto.io/v1alpha1` exists.

```bash
kubectl get crd | grep muto.io
```

If they are missing, see [CRDs not registered](../deployment/kubernetes/install.md#crds-not-registered).

### `unknown field` or `strict decoding error`

The manifest has a field that doesn't exist. This lists the real ones:

```bash
kubectl explain agentjob.spec --recursive
```

### `forbidden` When You Create a Job

Your own account lacks the permission:

```bash
kubectl auth can-i create agentjobs.muto.io -n <tenant-namespace>
```

An administrator can grant it for this namespace with a Role:

```bash
kubectl create role agentjob-editor -n <tenant-namespace> \
  --verb=get,list,watch,create,delete --resource=agentjobs.muto.io
kubectl create rolebinding agentjob-editor -n <tenant-namespace> \
  --role=agentjob-editor --user=<user>
```

Whoever can create jobs can [run any image](../architecture/security-model.md#access-control) in the namespace. Don't solve permission problems with `cluster-admin`.

## Cloud Foundry

### Operator

```bash
cf app muto-operator
cf logs muto-operator --recent
```

The operator reads the CF API address and credentials from [environment variables](../configuration/environment-variables.md#cf_api_url-cf_username-cf_password), not from bound services. After you change one with `cf set-env`, run `cf restart muto-operator`.

### Tasks Fail or Don't Start

Agents are tasks of runner apps in the tenant's space:

```bash
cf target -o <org> -s <space>
cf apps
cf tasks <runner-app>
cf logs <runner-app> --recent
```

- **Every agent needs a `command`** on Cloud Foundry.
- **Quota exceeded**: Find the quota with `cf space <space>` and `cf org <org>`, and its limits with `cf space-quota <quota>` or `cf org-quota <quota>`. To raise the total memory: `cf update-space-quota <quota> -m 10G`. A quota applies to every space that uses it.
- **The image isn't staged**: Docker apps need `cf enable-feature-flag diego_docker`. See [Agent runner apps](https://github.com/muto-io/muto/blob/main/deploy/cf/README.md#agent-runner-apps).

## Reading the Operator's Log

The operator logs one JSON object per line, unless `MUTO_LOG_FORMAT` is `console`:

```bash
# Errors, readable
kubectl logs -n muto-system deployment/muto-operator --tail=-1 \
  | jq -rR 'fromjson? | select(.level == "error") | "\(.controller) \(.namespace)/\(.name): \(.error)"'

# Everything about one job
kubectl logs -n muto-system deployment/muto-operator --tail=-1 | grep '"name":"<job-name>"'
```

The operator logs only errors of a job, not its phases. For the times, look at `startedAt` and `completedAt` in the job's status. More filters are in [Monitoring and Observability](./monitoring-observability.md#filtering-logs).

`MUTO_LOG_LEVEL=debug` adds messages of the Kubernetes libraries. Set it in your Helm values under `env`.

## Performance

### Operator Uses Too Much CPU

```bash
kubectl top pods -n muto-system
```

Reconcile intervals and concurrency are fixed. The load grows with the number of running agents, which are checked every 5 seconds. If the CPU limit slows the operator down, raise it in your `values.yaml`:

```yaml
resources:
  limits:
    cpu: "1"
```

Then [upgrade the release](../deployment/kubernetes/install.md#upgrade-muto). A change made with `kubectl edit` is lost with the next upgrade.

### Operator Uses Too Much Memory

Raise `resources.limits.memory` in the same way; the default is `128Mi`. The operator keeps all Tenants, jobs and fleets in memory, so set [`ttlAfterCompletion`](../api-reference/crd-types.md#spec_1) on your jobs to have finished ones deleted.

See [Performance Tuning](./performance-tuning.md).

## Recovery Procedures

### Restart the Operator

Running agents continue during a restart:

```bash
kubectl rollout restart deployment/muto-operator -n muto-system
kubectl rollout status deployment/muto-operator -n muto-system
```

### Delete Jobs by Phase

Deleting a job deletes its Pods and their logs, and ends agents that are still running. `AgentJob` has no field selector for the phase, so list the jobs with `jq` first:

```bash
kubectl get agentjobs -n <tenant-namespace> -o json \
  | jq -r '.items[] | select(.status.phase == "Failed") | .metadata.name' > jobs-to-delete.txt
cat jobs-to-delete.txt
```

If the list is right:

```bash
xargs -r kubectl delete agentjob -n <tenant-namespace> < jobs-to-delete.txt
```

### Recreate a Tenant

Recreating a Tenant rarely helps: it is only a name and a namespace, and `kubectl apply` can change it in place. If you do need to, export it first:

```bash
kubectl get tenant <tenant-name> -o json | jq '{apiVersion, kind, spec, metadata: (.metadata
  | {name, labels, annotations}
  | del(.annotations["kubectl.kubernetes.io/last-applied-configuration"]?)
  | with_entries(select(.value != null)))}' > tenant.json
jq -e .spec.namespace tenant.json
```

The last command must print the Tenant's namespace. If it prints `null`, an error or nothing, stop here: the export failed.

Then delete the Tenant and its finalizer, and apply it again:

```bash
kubectl delete tenant <tenant-name> --wait=false
kubectl patch tenant <tenant-name> --type merge -p '{"metadata":{"finalizers":null}}'
kubectl apply -f tenant.json
```

The namespace, the jobs and their Pods stay. To remove these too, see [Deleting a Tenant](../configuration/multi-tenant-setup.md#what-the-reconciler-does-on-delete); deleting the namespace **destroys everything in it**.

For lost namespaces, CRDs or clusters, see [Backup and Recovery](./backup-recovery.md#recovering-from-failures).

---

## Getting Help

If issues persist, collect diagnostics:

```bash
kubectl version > versions.txt
kubectl get deployment muto-operator -n muto-system \
  -o jsonpath='{.spec.template.spec.containers[0].image}{"\n"}' >> versions.txt
kubectl logs -n muto-system deployment/muto-operator --tail=1000 > operator.log
kubectl get agentjob <job-name> -n <tenant-namespace> -o yaml > job.yaml
kubectl describe pods -n <tenant-namespace> -l muto.io/job=<job-name> > pods.txt
```

Then open an [issue](https://github.com/muto-io/muto/issues) with these files and a description of the expected and actual behavior. Issues are public: remove credentials, internal host names and other confidential data first.

---

**See Also:**

- [Monitoring and Observability](./monitoring-observability.md) - metrics and logs
- [Performance Tuning](./performance-tuning.md) - what limits throughput
- [Environment Variables](../configuration/environment-variables.md) - all configuration options
