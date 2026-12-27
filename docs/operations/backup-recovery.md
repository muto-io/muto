# Backup and Recovery

What to back up in a Muto installation, how to restore it, and how to recover from common failures.

The commands need `kubectl` and `jq`. Before any command that changes something, check which cluster you are connected to:

```bash
kubectl config current-context
```

How you restart or reinstall the operator depends on how it runs:

- **Helm chart**: The `helm` commands, and the `kubectl` commands for `muto-system`, are only for this. They assume the release `muto-operator` in the namespace `muto-system`.
- **Cloud Foundry app**, [pushed with `cf push`](../deployment/cloudfoundry/install.md#step-4-deploy-muto-operator): Follow the parts marked **Cloud Foundry app** instead. They assume the app `muto-operator`, and that you have targeted its space, for example with `cf target -o muto-platform -s muto-system`. Check it with `cf target` before any `cf` command that changes something.

!!! danger "Never install the chart when the operator is a Cloud Foundry app"
    You would have two operators for the same resources. With its default values, the one from the chart looks for the agents on Kubernetes: it marks running jobs as `Failed`, and lets deleted jobs disappear while their Cloud Foundry tasks keep running.

## What to Back Up

The operator stores nothing itself: its state is in the Muto resources in the Kubernetes API.

| What | Where it is | How to back it up |
|---|---|---|
| `Tenant`, `AgentJob` and `AgentFleet` resources | Kubernetes API | [Export](#back-up-the-muto-resources) or [Velero](#automated-backups-with-velero) |
| Helm chart: values and image tag | Helm release in `muto-system` | Export; better, keep your `values.yaml` in version control |
| Cloud Foundry app: manifest, credentials, and the version you built | Your clone and the app's environment | Manifest and version in version control, credentials in a secret store |
| What you added to tenant namespaces: Secrets, quotas, network policies, RBAC, and the `imagePullSecrets` of the `default` ServiceAccount | Kubernetes API | Version control or Velero. Muto doesn't create these, so it can't recreate them |
| Agent output | Wherever your agents write it | [Tools of that storage](#agent-output-and-message-bus) |
| Messages | Your message bus, if you run one | [Tools of that bus](#agent-output-and-message-bus) |
| Agent logs | Pods; deleted with the job | A log collector |

!!! warning "Restoring an AgentJob runs it again"
    A restored `AgentJob` has no status, so the operator treats it as new and starts all its agents, even if the job had finished before the backup. Restore only jobs that you want to run again, and that are safe to run twice.

## Recovery Objectives

Muto has no measured recovery times. What they depend on:

- **Recovery time**: Restarting the operator takes as long as a Pod needs to start. Rebuilding a cluster takes as long as the cluster, a Helm install, and the restore of your own resources. Measure it in a [restore drill](#restore-drill).
- **Recovery point**: You lose the resources created since your last backup. Keep the manifests of Tenants and jobs in version control to lose none of them.
- **Running agents**: On Kubernetes, an agent whose Pod is lost isn't resumed. Its job becomes `Failed`, after a [manual step](#a-lost-node) if the node is lost too, and you have to submit it again. On Cloud Foundry, agents are CF tasks and keep running when the Kubernetes cluster with the Muto resources is lost.

## Back Up the Muto Resources

This script exports the resources to a new directory. It only reads from the cluster. **Cloud Foundry app**: Leave out the two commands under "Only for the Helm chart", otherwise the script stops there:

```bash
#!/usr/bin/env bash
# muto-backup.sh - export the Muto resources to ./muto-backup-<time>
set -euo pipefail
umask 077   # the Helm values can contain credentials

dir="muto-backup-$(date -u +%Y%m%dT%H%M%SZ)"
mkdir "$dir"

# Everything, including status, for reference. Don't apply this file.
kubectl get tenants,agentjobs,agentfleets -A -o json > "$dir/all-for-reference.json"

# Without the fields that the cluster sets, and without objects being deleted
clean='{apiVersion: "v1", kind: "List", items: [
  .items[]
  | select(.metadata.deletionTimestamp == null)
  | {apiVersion, kind, spec, metadata: (.metadata
      | {name, namespace, labels, annotations}
      | del(.annotations["kubectl.kubernetes.io/last-applied-configuration"]?)
      | with_entries(select(.value != null)))}
]}'
unfinished='.items |= map(select(.status.phase as $p
  | ["Succeeded", "Failed", "Terminating"] | index($p) | not))'

kubectl get tenants -o json | jq "$clean" > "$dir/tenants.json"
kubectl get agentfleets -A -o json | jq "$clean" > "$dir/agentfleets.json"
kubectl get agentjobs -A -o json | jq "$unfinished | $clean" > "$dir/unfinished-jobs.json"

# Only for the Helm chart: the settings and the image of the operator
helm get values muto-operator -n muto-system -o yaml > "$dir/values.yaml"
kubectl get deployment muto-operator -n muto-system \
  -o jsonpath='{.spec.template.spec.containers[0].image}{"\n"}' > "$dir/image.txt"

count() { jq '.items | length' "$dir/$1"; }
echo "Tenants: $(count tenants.json), fleets: $(count agentfleets.json), unfinished jobs: $(count unfinished-jobs.json)"
jq -r '[.items[] | select(.metadata.deletionTimestamp != null)]
  | "Skipped because they are being deleted: \(length)",
    (.[] | "  \(.kind) \(.metadata.namespace // "")/\(.metadata.name)")' "$dir/all-for-reference.json"
echo "Backup written to $dir"
```

If a command fails, the script stops and doesn't print the last line. Treat that directory as incomplete.

Check that the counts are what you expect, and that you don't need any of the skipped objects. If someone has just deleted the CRDs, **all** Tenants are skipped and `tenants.json` is empty: don't replace an older backup with this one, and follow [The CRDs Were Deleted](#the-crds-were-deleted).

Copy the directory to storage outside the cluster, for example:

```bash
aws s3 cp --recursive muto-backup-<time>/ s3://<bucket>/muto-backup-<time>/
```

- `values.yaml` contains your Cloud Foundry password if you set it with `env.CF_PASSWORD`. Encrypt the storage and limit who can read it.
- Let the storage delete old backups, for example with a lifecycle rule limited to this prefix. A delete command in the backup script can remove your good backups if it is wrong.
- To run the script regularly, use a scheduler on a machine that has access to the cluster, and alert when it fails.

## Automated Backups with Velero

[Velero](https://velero.io/docs/) backs up Kubernetes resources to object storage on a schedule. Install it as its documentation describes for your storage provider, then:

```bash
velero schedule create muto-daily \
  --schedule="0 2 * * *" \
  --include-resources tenants.muto.io,agentjobs.muto.io,agentfleets.muto.io \
  --include-cluster-resources=true \
  --ttl 720h
```

`Tenant` is cluster-scoped. A backup limited with `--include-namespaces` leaves Tenants out unless you also set `--include-cluster-resources=true`.

This covers the Muto resources only. Back up what you added to the tenants' namespaces with a schedule of its own, without jobs, fleets and Pods. Otherwise, restoring a namespace also starts all its agents again:

```bash
velero schedule create muto-tenant-namespaces \
  --schedule="30 2 * * *" \
  --include-namespaces <tenant-namespace>,<tenant-namespace> \
  --exclude-resources agentjobs.muto.io,agentfleets.muto.io,pods \
  --ttl 720h
```

Add the namespace of each new Tenant to it. Volumes that Velero backs up through Pods (File System Backup) aren't covered without the Pods; back up such workloads separately.

Check the result of a backup, not only that it ran:

```bash
velero backup get
velero backup describe <backup-name> --details
```

Muto doesn't export backup metrics. Alert on Velero's own, for example `velero_backup_last_successful_timestamp` and `velero_backup_failure_total`.

## Restore

Follow these steps for a new cluster, or for one where Muto's resources are gone. In a cluster that still has them, `kubectl apply` puts the Tenants back to the state in the backup and undoes later changes.

**1. Install Muto** from a clone of the repository.

**Cloud Foundry app**: What to do depends on what you lost:

- **Only the CRDs**: Install them, then restart the app:

    ```bash
    kubectl apply -f deploy/crds/
    cf restart muto-operator
    ```

- **The cluster**: The app needs a kubeconfig for the new one. With `kubectl` connected to the new cluster, follow [Cluster access](https://github.com/muto-io/muto/blob/main/deploy/cf/README.md#cluster-access). This installs the CRDs and creates `muto-kubeconfig`. Then give it to the app:

    ```bash
    cf set-env muto-operator KUBECONFIG_B64 "$(base64 < muto-kubeconfig | tr -d '\n')"
    cf restart muto-operator
    rm muto-kubeconfig
    ```

- **The app**, with or without the cluster: Do [step 2](../deployment/cloudfoundry/install.md#step-2-prepare-muto-application) of the installation, which builds the binary and creates the kubeconfig, and then [step 4](../deployment/cloudfoundry/install.md#step-4-deploy-muto-operator). Use your own manifest and credentials, and build the version you ran before.

Check with `cf app muto-operator` that the instance is running, and go on with step 2.

**Helm chart**: Use the values and image tag of the backup. This also installs the CRDs:

```bash
cat muto-backup-<time>/image.txt     # the part after the colon is the tag
helm install muto-operator ./deploy/helm/muto \
  --namespace muto-system --create-namespace \
  -f muto-backup-<time>/values.yaml \
  --set image.tag=<tag>
kubectl rollout status deployment/muto-operator -n muto-system
```

If you need a pull secret for the operator image, [create it](../deployment/kubernetes/install.md#step-2-create-image-pull-secrets-if-using-private-registry) in `muto-system` first.

Without a backup, use the `values.yaml` you installed with, and the image tag you ran. If you don't have the file either, leave out `-f` and set again what you had changed. If this release runs its agents on Cloud Foundry, that includes `env.MUTO_PLATFORM` and the `env.CF_*` values: with the defaults, the operator runs agents on Kubernetes and doesn't find the existing CF tasks.

**2. Restore the Tenants.** The operator creates their namespaces:

```bash
kubectl apply -f muto-backup-<time>/tenants.json
kubectl wait tenants --all --for=jsonpath='{.status.ready}'=true --timeout=2m
```

With Velero, use this instead of the first command:

```bash
velero restore create --from-backup <backup-name> \
  --include-resources tenants.muto.io --include-cluster-resources=true
```

**3. Restore what you added to the tenants' namespaces**, such as Secrets, quotas, network policies, RBAC, and the `imagePullSecrets` of the `default` ServiceAccount. Do this before the jobs, which may need them.

!!! danger "A Velero restore of a whole namespace runs every job in it again"
    This includes the finished jobs. Always exclude jobs and Pods, even if you think that the backup doesn't contain them.

```bash
velero restore create --from-backup <backup-name> \
  --include-namespaces <tenant-namespace> \
  --exclude-resources agentjobs.muto.io,agentfleets.muto.io,pods
```

**4. Restore the jobs you want to run again.** First make sure that their old agents have ended, otherwise a second copy runs beside them:

- **Cloud Foundry**: Tasks survive the loss of the Kubernetes cluster, and Muto doesn't recognize them as agents of the restored job. Look for tasks in the state `RUNNING` in each tenant's space. Wait for them, or terminate them:

    ```bash
    cf target -o <org> -s <space>
    cf apps                                    # find the runner apps
    cf tasks <runner-app>
    cf terminate-task <runner-app> <task-id>   # ends the agent
    ```

- **Kubernetes**: If the old cluster still runs, its agents do too.

Then look at the list of jobs:

```bash
jq -r '.items[] | "\(.metadata.namespace)/\(.metadata.name)"' muto-backup-<time>/unfinished-jobs.json
```

Choose the jobs that may run a second time. Leave out those whose old agents have finished their work. Copy only the chosen ones to a new file, and check it:

```bash
jq '.items |= map(select("\(.metadata.namespace)/\(.metadata.name)"
  | IN("tenant-a/import", "tenant-b/report")))' \
  muto-backup-<time>/unfinished-jobs.json > jobs-to-run.json

jq -r '.items[] | "\(.metadata.namespace)/\(.metadata.name)"' jobs-to-run.json
```

Then start them:

```bash
kubectl apply -f jobs-to-run.json
```

**5. Restore the fleets**, if you use them:

```bash
kubectl apply -f muto-backup-<time>/agentfleets.json
```

**6. Verify** with a [test job](../deployment/kubernetes/install.md#test-basic-job-scheduling), and look for errors in the operator's log:

```bash
kubectl get tenants -o custom-columns=NAME:.metadata.name,NAMESPACE:.spec.namespace,READY:.status.ready
kubectl get agentjobs -A
kubectl logs -n muto-system deployment/muto-operator | grep '"level":"error"'
```

**Cloud Foundry app**: Read the log with `cf logs muto-operator --recent | grep '"level":"error"'`.

## Agent Output and Message Bus

Muto stores neither. An `AgentJob` can't mount volumes, so agents write their results to external storage, and a message bus is something you run.

- **Object storage**: Turn on versioning, and replicate the bucket to another region if you need to survive the loss of one.
- **Databases**: Use the database's own backups.
- **NATS JetStream**: The [NATS CLI](https://github.com/nats-io/natscli) has `nats stream backup` and `nats stream restore`. Don't copy the files of a running server.
- **Kafka**: Replication protects against the loss of a broker, not against deleted topics or data. To survive the loss of a cluster, mirror the topics to another one, for example with MirrorMaker 2. Keep topic definitions and ACLs in version control.

## Recovering from Failures

### The Operator Crashes

While the operator is down, running agents continue. New jobs aren't started, finished ones aren't recorded, and deleted Muto resources stay in `Terminating`. When it is back, the operator picks up where it left off.

**Cloud Foundry app**: Look for the cause with `cf events muto-operator` and `cf logs muto-operator --recent`. Correct a wrong variable in the manifest and with `cf set-env`, then run `cf restart muto-operator`. To go back to an older version, copy your manifest out of the clone, check that version out, and [build and push it](https://github.com/muto-io/muto/blob/main/deploy/cf/README.md#updating) **with your own manifest**. The push sets the variables to the values in the manifest, and the one in the repository sets `CF_ISOLATION_TIER: dedicated`. The app keeps the credentials and kubeconfig that you set with `cf set-env`.

**Helm chart**:

```bash
# Why did it stop?
kubectl get pods -n muto-system
kubectl logs -n muto-system deployment/muto-operator --previous
kubectl describe pods -n muto-system -l app.kubernetes.io/name=muto
```

If a changed setting is the cause, correct it in your `values.yaml` and [upgrade the release](../deployment/kubernetes/install.md#upgrade-muto). If an upgrade is the cause, go back to the previous revision:

```bash
helm history muto-operator -n muto-system
helm rollback muto-operator <revision> -n muto-system
kubectl rollout status deployment/muto-operator -n muto-system
```

A rollback restores the image **tag** of that revision. If both revisions use the same tag, such as the default `latest`, the image doesn't change. Then [upgrade](../deployment/kubernetes/install.md#upgrade-muto) with `image.tag` set to the older version instead, for example `sha-<short commit>`.

A rollback also brings back that revision's CRD schemas. Fields that they don't have are dropped from your objects when these are next written.

### The Operator's Namespace Was Deleted

The CRDs, Tenants and jobs aren't in `muto-system`, so they are still there. Wait until the old namespace is gone.

**Cloud Foundry app**: The namespace held the service account of the operator, so its kubeconfig doesn't work any more. Create a new one as for a lost cluster in [step 1 of the restore](#restore).

**Helm chart**: Do [step 1 of the restore](#restore). Use the same release name and namespace as before, otherwise Helm refuses to take over the CRDs.

Don't delete and recreate `muto-system` as a repair: it doesn't fix anything that a restart doesn't, and it deletes the Helm release and your pull secrets.

### A Tenant's Namespace Was Deleted

All jobs, Pods, Secrets and other objects in it are lost. The Tenant itself still exists, but the operator can take hours to notice that the namespace is missing. Once the old namespace is completely gone, create it again:

```bash
kubectl get namespace <tenant-namespace>     # wait for NotFound
kubectl create namespace <tenant-namespace>
kubectl label namespace <tenant-namespace> muto.io/tenant=<tenant-name>
```

Then continue with [steps 3 and 4 of the restore](#restore) for this namespace.

If the old namespace stays in `Terminating`, check that the operator is running: it has to remove the finalizers of the jobs.

### The CRDs Were Deleted

Deleting a CRD deletes **every object of its kind** in the whole cluster. `helm uninstall` keeps the CRDs, unless the release came from [an older chart](../deployment/kubernetes/helm-chart.md#releases-installed-from-an-older-chart).

See which CRDs are affected:

```bash
kubectl get crd tenants.muto.io agentjobs.muto.io agentfleets.muto.io \
  -o custom-columns=NAME:.metadata.name,DELETED:.metadata.deletionTimestamp
```

- **`NotFound`**: The CRD and its objects are gone. You can only restore them from a backup.
- **A time under `DELETED`**: The CRD waits for the finalizers of its objects. **These objects are still there, and this is your last chance to save them.** The backup script above skips them.
- **`<none>`**: The CRD and its objects aren't affected.

Tenants wait because the operator can't remove their finalizer. Jobs wait only while the operator isn't running, for example after `helm uninstall` or `cf stop`. **Don't start or install the operator before step 3**: it ends the agents of these jobs and lets the jobs disappear.

**1. Export the objects** of each CRD that has a time under `DELETED`:

```bash
export='{apiVersion: "v1", kind: "List", items: [
  .items[]
  | select(.status.phase as $p | ["Succeeded", "Failed", "Terminating"] | index($p) | not)
  | {apiVersion, kind, spec, metadata: (.metadata
      | {name, namespace, labels, annotations}
      | del(.annotations["kubectl.kubernetes.io/last-applied-configuration"]?)
      | with_entries(select(.value != null)))}
]}'

# If the CRD of the Tenants is being deleted
kubectl get tenants -o json | jq "$export" > tenants-rescued.json

# If the CRD of the AgentJobs is being deleted: jobs that haven't finished
kubectl get agentjobs -A -o json | jq "$export" > unfinished-jobs-rescued.json
```

**2. Check the files.** The first must list all your Tenants with their namespaces, the second all jobs that you may want to run again. If a file is empty or an object is missing, don't go on until you know why:

```bash
jq -r '.items[] | "\(.metadata.name) \(.spec.namespace)"' tenants-rescued.json
jq -r '.items[] | "\(.metadata.namespace)/\(.metadata.name)"' unfinished-jobs-rescued.json
```

**3. Only if the CRD of the Tenants is being deleted, remove the finalizer** of each Tenant. This deletes it for good:

```bash
kubectl patch tenant <tenant-name> --type merge -p '{"metadata":{"finalizers":null}}'
```

**4. Make sure that the operator is running.** It ends the agents of the jobs being deleted, and removes the finalizers of these jobs.

**Cloud Foundry app**: Don't install the chart. Check the app, and start it if it is stopped. The operator needs all three CRDs to start, so first install those that are gone, from a clone of the repository:

```bash
cf app muto-operator             # is the instance running?

# Only if it isn't
kubectl apply -f deploy/crds/
cf start muto-operator           # cf restart, if the app is started but crashed
cf app muto-operator             # the instance must be running
```

If the app is gone, deploy it again as in [step 1 of the restore](#restore). Then go on with step 5.

**Helm chart**: Look at the `STATUS` of the release:

```bash
helm status muto-operator -n muto-system
```

- **`deployed`**: The release exists. Go on with the check below.
- **`release: not found`**: Do [step 1 of the restore](#restore), which installs it, also if you have no backup. Then come back here.
- **`uninstalled`**: Someone kept the history of a removed release. Remove it with `helm uninstall muto-operator -n muto-system`, then do the same as for `not found`.
- **`failed` or `pending-...`**: The last Helm command didn't finish. Go on with the check below. If no Pod is ready, or step 6 reports that another operation is in progress, go back to the last working revision with `helm history` and `helm rollback`. If there is no working revision, for example because the first installation failed:
    1. Run `helm get manifest muto-operator -n muto-system | grep resource-policy`. It must print a line for each of the three CRDs. If it doesn't, stop: the next command can delete the CRDs with all their objects, see [older charts](../deployment/kubernetes/helm-chart.md#releases-installed-from-an-older-chart).
    2. Save the values with `helm get values muto-operator -n muto-system -o yaml > muto-values.yaml`. The file can contain credentials. Note the image tag, which `helm get manifest muto-operator -n muto-system | grep image:` shows.
    3. Run `helm uninstall muto-operator -n muto-system`, which then keeps the CRDs.
    4. Do the same as for `not found`, with this file and tag. Correct the values first if they made the installation fail.

With the chart, always check that a Pod of the operator is ready. `kubectl rollout status` isn't enough here, because it also reports success for a Deployment scaled to 0:

```bash
kubectl get pods -n muto-system -l app.kubernetes.io/name=muto   # READY must be 1/1

# If there is no Pod because the Deployment was scaled to 0
kubectl scale deployment/muto-operator -n muto-system --replicas=1
```

**5. Wait until no CRD is being deleted any more.** Repeat the first command of this section until no CRD has a time under `DELETED`. A CRD that is `NotFound` is fine here.

**6. Install the missing CRDs**, from a clone of the repository. Do this after a new installation in step 4 too, because CRDs that were still being deleted then are gone now.

**Cloud Foundry app**:

```bash
kubectl apply -f deploy/crds/
kubectl get crd | grep muto.io
cf restart muto-operator
```

Then go on with step 7.

**Helm chart**: Upgrade the release:

```bash
helm upgrade muto-operator ./deploy/helm/muto -n muto-system \
  -f muto-backup-<time>/values.yaml --set image.tag=<tag>
kubectl get crd | grep muto.io
kubectl rollout restart deployment/muto-operator -n muto-system
```

Without a backup, use the same values and tag as in step 4. If the release had never been removed, `helm get values muto-operator -n muto-system -o yaml` prints its values.

If the CRDs don't come back, apply them from the clone: `kubectl apply -f deploy/crds/`.

**7. Restore the objects** of the CRDs that were deleted. The tenants' namespaces and what you added to them weren't deleted.

- **Tenants**: The file also contains Tenants that someone had deleted on purpose before, because deleted Tenants stay in `Terminating`. They would come back, so copy only the ones you want:

    ```bash
    jq '.items |= map(select(.metadata.name | IN("tenant-a", "tenant-b")))' \
      tenants-rescued.json > tenants-to-restore.json
    kubectl apply -f tenants-to-restore.json
    ```

    Then wait until they are ready, as in [step 2 of the restore](#restore).
- **Jobs**: Follow [step 4 of the restore](#restore), with `unfinished-jobs-rescued.json` instead of the file from the backup. It also contains jobs that someone had deleted on purpose shortly before; don't choose those.
- **Fleets**: They have no finalizer, so they are gone at once. Follow [step 5 of the restore](#restore).

For what you couldn't export, use your last backup.

### Node Maintenance or Failure

Agents are Pods without a controller. Nothing starts them on another node, so a job whose Pod is evicted or drained becomes `Failed`.

#### Planned Maintenance

Before you drain a node, stop new Pods from going there and let its agents finish:

```bash
kubectl cordon <node>
kubectl get pods -A -l muto.io/tenant --field-selector spec.nodeName=<node>
```

When no agent is running there any more:

```bash
kubectl drain <node> --ignore-daemonsets
```

This deletes the Pods of finished agents with their logs, so save the logs you need first. `kubectl drain` stops with an error if an agent is still running. With `--force` it goes on, which **ends those agents and fails their jobs**.

After the maintenance, allow new Pods on the node again:

```bash
kubectl uncordon <node>
```

#### A Lost Node

When a node stops responding, Kubernetes marks its Pods for deletion after about 5 minutes, but can't confirm that they have ended. They stay in `Terminating`, and their jobs stay `Running` until the Pods are removed.

1. Find the agents on the node:

    ```bash
    kubectl get nodes
    kubectl get pods -A -l muto.io/tenant --field-selector spec.nodeName=<node>
    ```

2. If the node can come back soon, wait for it. Otherwise, make sure that the machine is **switched off**, for example in the console of your cloud provider. A node that is only cut off from the network still runs its agents, and they would run twice after step 4.
3. Remove the node from the cluster. Kubernetes then removes its Pods within a few minutes:

    ```bash
    kubectl delete node <node>
    ```

    To keep the Node object, remove the Pods one by one instead:

    ```bash
    kubectl delete pod <pod-name> -n <tenant-namespace> --grace-period=0 --force
    ```

4. The jobs become `Failed` once their other agents have finished too. [Submit them again](../usage/scheduling-agent-jobs.md#retries). The logs of the lost agents are gone, unless a collector saved them.

### etcd Is Lost or Corrupt

This affects the whole cluster, not only Muto. With a managed cluster, contact your provider. Otherwise follow [Restoring an etcd cluster](https://kubernetes.io/docs/tasks/administer-cluster/configure-upgrade-etcd/#restoring-an-etcd-cluster) in the Kubernetes documentation, for your version of etcd and your kind of control plane.

Restoring a snapshot sets **all** resources of the cluster back to that time. Afterwards, check the jobs: some that had finished may be shown as `Running` or start their agents again.

If you can't restore etcd, build a new cluster and [restore Muto](#restore) there.

### The Message Bus Lost Data

The operator doesn't use the bus, so Muto itself needs no recovery. Restore the bus with its own tools. Then find the jobs whose agents depended on the lost messages, and [submit them again](../usage/scheduling-agent-jobs.md#retries).

## Restore Drill

A backup you have never restored may not work. Try it regularly, for example every quarter:

!!! danger "Keep the drill away from production on Cloud Foundry"
    A test cluster alone isn't enough. `cf` commands change the operator in the space you have targeted, and Muto finds a tenant's org and space by name, so restored jobs would run in the production spaces.

    - Use a test org with its own space for the operator, and a space for each Tenant you restore, with the name of the Tenant. A separate Cloud Foundry is safer still.
    - Give the account in `CF_USERNAME` the role Space Developer in each of these Tenant spaces: `cf set-space-role <account> <test-org> <tenant> SpaceDeveloper`. Without it, the jobs stay `Pending`.
    - Push a runner app `muto-<tenant>-<role>` to the Tenant's test space for each role without an `image`, before you restore its jobs. Otherwise they stay `Pending`. Do the same for roles whose own runner app you use instead of the image. Bind only test services to these apps.
    - Set `CF_SHARED_ORG` to the test org and `CF_ISOLATION_TIER` to `shared` for the drill, also if production uses `dedicated`. With the chart, add `--set env.CF_SHARED_ORG=<test-org> --set env.CF_ISOLATION_TIER=shared` to the installation.
    - Before every command that changes something, check with `cf target` that the test org and space are targeted. Replace the org and space in the `cf target` commands you copy: those in the installation guide target `muto-platform`.
    - In step 4 of the restore, don't terminate any tasks: those of the old jobs are your production agents.

1. Create an empty test cluster, and check with `kubectl config current-context` that you are connected to it and not to production.
2. Go through the [restore](#restore), and note how long it takes. If your operator is a Cloud Foundry app, deploy a new one in the test space, as for a lost app and cluster. In step 4, restore only jobs that can do no harm: restored agents really run, and can write to the storage and databases they reach.
3. Run a test job and check that metrics and logs arrive.
4. Test a restart of the operator, as described below.
5. Update your notes. Delete the jobs of the drill while the operator is running, so that it ends their agents. Then delete the test cluster, and on Cloud Foundry the test org.

To see that the operator recovers from a restart, run `cf target` and then `cf restart muto-operator` for a **Cloud Foundry app**. With the **Helm chart**, delete its Pod:

```bash
kubectl delete pod -n muto-system -l app.kubernetes.io/name=muto
kubectl rollout status deployment/muto-operator -n muto-system
```

This interrupts reconciling for a short time; running agents aren't affected.

## Best Practices

1. **Keep manifests in version control** - Tenants, Helm values, and what you add to the namespaces
2. **Automate backups** and alert when one fails
3. **Store backups outside the cluster**, encrypted
4. **Test the restore**, not only the backup
5. **Make agents safe to run twice**, so that a restored job does no harm

---

**See Also:**

- [Monitoring and Observability](./monitoring-observability.md) - metrics and logs of the operator
- [Troubleshooting](./troubleshooting.md) - diagnosing problems
- [Production Checklist](../deployment/production-checklist.md) - before you go live
