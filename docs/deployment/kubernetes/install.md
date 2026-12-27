# Installing Muto on Kubernetes

Deploy Muto to a production Kubernetes cluster.

## Prerequisites

### Kubernetes Cluster Requirements

- **Kubernetes version:** 1.24 or later
- **Resources:** The operator requests 100m CPU and 64Mi memory by default. Size the nodes for your agents, which run as Pods.
- **Storage:** None. The operator keeps its state in the custom resources.
- **RBAC:** Cluster-admin access for initial setup

### Required Tools

- **kubectl:** Version matching your cluster (within 1 minor version)
- **Helm:** Version 3.10 or later
- **git:** To get the chart

### Image Registry Access

The cluster must be able to pull the operator image, by default `ghcr.io/muto-io/muto-operator:latest`:

- **GitHub registry:** Each commit on `main` is published as `latest` and as `sha-<short commit>`.
- **Your own registry:** If your cluster can't pull from `ghcr.io/muto-io`, for example because it is air-gapped, [build and push the images](../../getting-started/installation.md#build-docker-images) to your registry and set `image.repository` and `image.tag` in Step 3.
- **Private registry:** Configure an image pull secret, see Step 2.

## Step 1: Prepare the Cluster

### Create Namespace

Create a dedicated namespace for Muto:

```bash
kubectl create namespace muto-system
```

### Verify Cluster Access

Ensure you have cluster-admin access:

```bash
kubectl auth can-i '*' '*' --all-namespaces
```

Expected output: `yes`

## Step 2: Create Image Pull Secrets (If Using Private Registry)

If using a private Docker registry, create an image pull secret:

```bash
kubectl create secret docker-registry muto-registry \
  --docker-server=<registry.example.com> \
  --docker-username=<username> \
  --docker-password=<password> \
  --docker-email=<email> \
  -n muto-system
```

Then name it in the `values.yaml` you install with in Step 3:

```yaml
imagePullSecrets:
  - name: muto-registry
```

This covers the operator image only. For agent images from a private registry, create such a secret in the tenant's namespace too and add it to the `imagePullSecrets` of that namespace's `default` ServiceAccount, which the agent Pods use.

## Step 3: Install Muto Using Helm

### Chart Location

Install the chart from a clone of the repository. The release workflow publishes it to an OCI registry only for version tags, and there is no release yet.

```bash
git clone https://github.com/muto-io/muto.git
cd muto
```

### Install Muto

Run one of the following from the root of the clone.

**Default values:**

```bash
helm install muto-operator ./deploy/helm/muto \
  --namespace muto-system \
  --create-namespace
```

**Custom namespace** (replace `muto-system` in the rest of this guide):

```bash
helm install muto-operator ./deploy/helm/muto \
  --namespace my-operators \
  --create-namespace
```

**With custom values file:**

```bash
helm install muto-operator ./deploy/helm/muto \
  -f values.yaml \
  --namespace muto-system
```

See the [Helm Chart Reference](./helm-chart.md#values-reference) for all values.

### Verify Installation

Check that all pods are running:

```bash
kubectl get pods -n muto-system

# Expected output:
# NAME                              READY   STATUS    RESTARTS   AGE
# muto-operator-7d8f9c5d4b-abc12    1/1     Running   0          2m
```

Check CRDs are registered:

```bash
kubectl get crd | grep muto.io

# Expected output:
# agentfleets.muto.io                   2026-09-03T10:00:00Z
# agentjobs.muto.io                     2026-09-03T10:00:00Z
# tenants.muto.io                       2026-09-03T10:00:00Z
```

## Step 4: Configure Muto

### Message Bus

The operator needs no message bus and doesn't connect to one, so the chart has no values for it. If your agents exchange messages over NATS or Kafka, run the broker yourself and have the agents connect to it. Muto only passes them a topic name, in `MUTO_MESSAGEBUS_TOPIC`; an `AgentJob` can't set other environment variables.

### Create Tenant

Create your first tenant. A `Tenant` is cluster-scoped; `spec.namespace` is where its jobs run, and the operator creates that namespace if it doesn't exist:

```bash
kubectl apply -f - <<'EOF'
apiVersion: muto.io/v1alpha1
kind: Tenant
metadata:
  name: default-tenant
spec:
  namespace: default-tenant
  isolationTier: shared
  messageBus:
    type: nats
EOF
```

`isolationTier` and `messageBus.type` have to be set, although nothing acts on these two values; see the [CRD reference](../../api-reference/crd-types.md#tenant).

Verify that the tenant is ready and its namespace exists:

```bash
kubectl get tenant default-tenant -o jsonpath='{.status.ready}'
# Expected: true
kubectl get namespace default-tenant
```

## Step 5: Verify Deployment

### Health Checks

Check the operator's health endpoints (port `8081`):

```bash
kubectl port-forward -n muto-system deployment/muto-operator 8081:8081 &
curl http://localhost:8081/healthz
# Expected: "ok"
curl http://localhost:8081/readyz
# Expected: "ok"
```

### Test Basic Job Scheduling

Create a test agent job, in the tenant's namespace:

```bash
kubectl apply -f - <<'EOF'
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: test-deployment
  namespace: default-tenant
spec:
  tenantRef: default-tenant
  trigger:
    type: manual
  agents:
    - role: test-agent
      image: hello-world:latest
EOF
```

On Kubernetes an agent runs its image's own entrypoint; here, `hello-world` prints a message and exits. (The image `busybox:latest` is an exception: Muto makes it sleep for 30 seconds.)

Monitor the job and read the output of its Pod, which is named `<job>-<role>`:

```bash
kubectl get agentjobs -n default-tenant
kubectl describe agentjob test-deployment -n default-tenant
kubectl logs -n default-tenant test-deployment-test-agent
```

Delete the job when you're done. This also deletes its Pod:

```bash
kubectl delete agentjob test-deployment -n default-tenant
```

### Expected Success Indicators

- [ ] All Muto pods are in Running state
- [ ] CRDs are registered (`kubectl get crd | grep muto.io`)
- [ ] Tenant is ready
- [ ] Test job goes through the phases `Pending`, `Running` and `Succeeded`
- [ ] Health check returns 200 OK

## Upgrade Muto

**Before you upgrade on Kubernetes older than 1.30:** delete any `AgentJob` with an empty `spec.agents` list. The new CRD requires at least one agent, and these versions then reject every update to an existing empty job, so the operator can neither mark it `Failed` nor finish deleting it. Such a job never ran anything. This lists them by namespace and name:

```bash
kubectl get agentjobs -A -o json \
  | jq -r '.items[] | select((.spec.agents // []) | length == 0) | "\(.metadata.namespace) \(.metadata.name)"'
```

To upgrade, update your clone and set the image tag to the version you want. With the default tag `latest` the Deployment doesn't change, so its Pods keep running the old image. Pass your `values.yaml` again if you installed with one:

```bash
git pull
helm upgrade muto-operator ./deploy/helm/muto \
  --namespace muto-system \
  -f values.yaml \
  --set image.tag=sha-<short commit>
```

Wait for rollout to complete:

```bash
kubectl rollout status deployment/muto-operator -n muto-system
```

## Uninstall Muto

`helm uninstall` keeps the Muto CRDs and your `Tenant`s, `AgentJob`s and `AgentFleet`s. Releases installed from an older chart don't: check [Releases installed from an older chart](helm-chart.md#releases-installed-from-an-older-chart) first.

To remove Muto and keep your objects:

```bash
helm uninstall muto-operator --namespace muto-system
```

To remove everything, delete your objects first, while the operator is still running to clean up after them. Deleted Tenants stay in `Terminating` until you [remove their finalizer](../../api-reference/crd-types.md#deletion), which the third command does for all of them:

```bash
kubectl delete agentjobs,agentfleets --all --all-namespaces
kubectl delete tenants --all --wait=false
kubectl get tenants -o name | xargs -I{} kubectl patch {} --type merge -p '{"metadata":{"finalizers":null}}'
helm uninstall muto-operator --namespace muto-system
kubectl delete crd agentjobs.muto.io agentfleets.muto.io tenants.muto.io
```

The tenants' namespaces stay. Delete the ones you no longer need, for example `kubectl delete namespace default-tenant`.

## Troubleshooting

### Operator pod not starting

Check logs:
```bash
kubectl logs -n muto-system deployment/muto-operator --tail=50
```

Check pod events:
```bash
kubectl describe pod -n muto-system -l app.kubernetes.io/name=muto
```

### CRDs not registered

Check whether the cluster knows them:
```bash
kubectl api-resources | grep muto
```

If they're missing, check whether the release installs them:
```bash
helm get values muto-operator -n muto-system --all | grep installCRDs
```

With `installCRDs: false` you manage the CRDs yourself. Apply them from the clone:
```bash
kubectl apply -f deploy/crds/
```

### Jobs that don't start

A job without a phase has a `tenantRef` that doesn't exist, or isn't in that Tenant's `spec.namespace`:
```bash
kubectl get tenants -o custom-columns=NAME:.metadata.name,NAMESPACE:.spec.namespace,READY:.status.ready
kubectl get agentjobs -A
```

A job that stays `Pending` has an agent that can't be created. The operator log says why:
```bash
kubectl logs -n muto-system deployment/muto-operator | grep <job name>
```

A job that stays `Running` may have a Pod that can't start, for example because its image can't be pulled or no node has room:
```bash
kubectl describe pods -n <tenant namespace> -l muto.io/job=<job name>
```

## Next Steps

- **[Helm Chart Reference](./helm-chart.md)** - Customize values and options
- **[Kubernetes Configuration](./configuration.md)** - Advanced K8s-specific settings
- **[Production Checklist](../production-checklist.md)** - Pre-launch verification
- **[Environment Variables](../../configuration/environment-variables.md)** - Every variable the operator reads

---
