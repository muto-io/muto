# Installing Muto on CloudFoundry

Deploy Muto to a CloudFoundry environment.

## Prerequisites

### CloudFoundry Environment

- **CloudFoundry instance:** With the v3 API
- **Admin access:** Ability to create organizations and spaces
- **Buildpacks:** Binary buildpack available in system buildpacks
- **Docker images:** If Muto is to run agents from images, `cf enable-feature-flag diego_docker`

### Required Tools

- **Kubernetes:** A cluster for Muto's Tenants and AgentJobs, plus `kubectl` and `helm`
- **cf CLI:** Version 8, see [Installing the cf CLI](https://docs.cloudfoundry.org/cf-cli/install-go-cli.html)
- **Go:** Version 1.27+, to build the operator
- **make** and **git**

### Credentials and Access

- CloudFoundry API endpoint (e.g., `https://api.cf.example.com`)
- Username and password of the account that Muto uses to run agents
- Org/space name where Muto will run

## Step 1: Prepare CloudFoundry Environment

### Log In to CloudFoundry

```bash
cf login -a https://api.cf.example.com --sso
# Or with username and password; the CLI asks for the password:
cf login -a https://api.cf.example.com -u admin
```

Verify login:
```bash
cf target
```

### Create Organization and Space

Create a dedicated organization for Muto:

```bash
cf create-org muto-platform
cf create-space muto-system -o muto-platform
```

Target the space:
```bash
cf target -o muto-platform -s muto-system
```

### Create Tenant Spaces

This guide uses `CF_ISOLATION_TIER: shared`, where each tenant's agents run in a space with the name of the Tenant:

```bash
cf create-space tenant-a -o muto-platform
cf create-space tenant-b -o muto-platform
```

The account that Muto uses needs the role Space Developer in each of them:

```bash
cf set-space-role muto-service muto-platform tenant-a SpaceDeveloper
cf set-space-role muto-service muto-platform tenant-b SpaceDeveloper
```

For the `dedicated` tier, see [Organization and Space Management](./configuration.md#organization-and-space-management).

## Step 2: Prepare Muto Application

### Clone and Build Muto

Get the source code:

```bash
git clone https://github.com/muto-io/muto.git
cd muto
```

Build the Linux binaries:

```bash
GOOS=linux GOARCH=amd64 make build
```

This creates `bin/muto-operator`, the operator, and `bin/muto-mcp`, which isn't used on CloudFoundry (see [Step 5](#step-5-mcp-server-optional)).

### Cluster Access and Manifest

Tenants and AgentJobs are Kubernetes objects, so the operator needs a cluster on
CloudFoundry too. Follow
[Cluster access](https://github.com/muto-io/muto/blob/main/deploy/cf/README.md#cluster-access)
to create the `muto-kubeconfig` file used in Step 4.

The operator is pushed with `deploy/cf/manifest.yml`. It sets the `dedicated` tier, so change these two variables in it for this guide:

```yaml
      CF_ISOLATION_TIER: shared
      CF_SHARED_ORG: muto-platform
```

## Step 3: Set Up Services

The operator needs no services: no message bus, no database and no credentials service. If your agents use a service, bind it to their runner app, see [Service Binding](./configuration.md#service-binding).

## Step 4: Deploy Muto Operator

### Push Application

Deploy to CloudFoundry:

```bash
cf target -o muto-platform -s muto-system
cp deploy/cf/.profile bin/
cf push -f deploy/cf/manifest.yml -p bin/ --no-start
cf set-env muto-operator KUBECONFIG_B64 "$(base64 < muto-kubeconfig | tr -d '\n')"
cf set-env muto-operator CF_API_URL https://api.cf.example.com
cf set-env muto-operator CF_USERNAME muto-service
cf set-env muto-operator CF_PASSWORD '<password>'
cf start muto-operator
rm muto-kubeconfig
```

Monitor deployment:

```bash
cf logs muto-operator --recent
```

The operator writes JSON lines to stdout, which `cf logs` shows as `OUT`. A successful start includes:

```
[APP/PROC/WEB/0] OUT {"level":"info","ts":1788431445.12,"logger":"muto-operator","msg":"starting muto-operator","platform":"cf"}
```

### Verify Deployment

Check application status:

```bash
cf app muto-operator
# Expected: requested state: started, instances: 1/1, and the instance is running
```

## Step 5: MCP Server (Optional)

`muto-mcp` speaks the Model Context Protocol over stdio, so it isn't deployed to CloudFoundry. Your MCP client starts it locally, and it currently works against Kubernetes only.

## Step 6: Configure Tenants

There are no per-tenant worker manifests to write. For a role with an `image`, the operator creates the runner app itself and sets `MUTO_TENANT` and `MUTO_ROLE` on it. You can also [push a runner app yourself](https://github.com/muto-io/muto/blob/main/deploy/cf/README.md#agent-runner-apps).

With `CF_ISOLATION_TIER: shared`, each tenant needs a space in `CF_SHARED_ORG` named after the tenant (see Step 1) before its first job runs.

Tenants and jobs are created with `kubectl`, not with `cf`. Use your own admin access to the cluster from [Cluster access](https://github.com/muto-io/muto/blob/main/deploy/cf/README.md#cluster-access), and check that `kubectl` points at it:

```bash
kubectl config current-context
```

Create the Tenant for the space `tenant-a`:

```bash
kubectl apply -f - <<'EOF'
apiVersion: muto.io/v1alpha1
kind: Tenant
metadata:
  name: tenant-a          # also the name of the space
spec:
  namespace: tenant-a     # Kubernetes namespace for its jobs
  isolationTier: shared
  messageBus:
    type: nats
EOF

kubectl wait tenant/tenant-a --for=jsonpath='{.status.ready}'=true --timeout=1m
```

The operator creates the namespace. `messageBus` must be set, but Muto doesn't connect to a bus. Repeat this for `tenant-b` if you use it.

## Step 7: Verify Installation

### Health Checks

The operator in `deploy/cf/manifest.yml` runs without a route (`no-route: true`) and uses CF's `process` health check. Its HTTP endpoints (`:8080/metrics`, `:8081/healthz`, `:8081/readyz`) are only reachable inside the container:

```bash
cf target -o muto-platform -s muto-system
cf ssh muto-operator -c 'curl -s localhost:8081/healthz'
# Expected: "ok"

cf ssh muto-operator -c 'curl -s localhost:8080/metrics | head -20'
# Expected: Prometheus metrics output
```

### Run a Test Job

This job runs one agent in the space `tenant-a`. It needs the feature flag `diego_docker`, and Cloud Foundry must be able to pull the image from Docker Hub:

```bash
kubectl apply -f - <<'EOF'
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: test-job
  namespace: tenant-a     # the Tenant's spec.namespace
spec:
  tenantRef: tenant-a
  trigger:
    type: manual
  agents:
    - role: hello
      image: busybox:1.36
      command: echo "Hello from CloudFoundry"
EOF
```

!!! note "If your platform doesn't run Docker images"
    Before you create the job, push a runner app for the role yourself. The name must be `muto-<tenant>-<role>`. Muto then runs the `command` in this app and ignores the `image`, which you can also leave out:

    ```bash
    cf target -o muto-platform -s tenant-a
    mkdir hello-app
    echo "Runner app of the test job" > hello-app/README
    cf push muto-tenant-a-hello -p hello-app -b binary_buildpack --task
    ```

Wait until the job has succeeded. It is `Pending` while Cloud Foundry stages the image:

```bash
kubectl wait agentjob/test-job -n tenant-a --for=jsonpath='{.status.phase}'=Succeeded --timeout=5m
```

The agent ran as a task of the runner app. Look at the task and its output:

```bash
cf target -o muto-platform -s tenant-a
cf apps                                 # muto-tenant-a-hello, with a hash if Muto pushed it
cf tasks <runner-app>                   # the task has the state SUCCEEDED
cf logs <runner-app> --recent           # shows "Hello from CloudFoundry"
```

If the wait times out, the phase shows where to look:

```bash
kubectl get agentjob test-job -n tenant-a
```

- **No phase**: The operator doesn't run, or the Tenant is missing or has another namespace. See `cf app muto-operator` and its log.
- **`Pending`**: The image is still being staged, or the agent can't be started, for example because the space or the role Space Developer is missing. The operator's log has the error:

    ```bash
    cf target -o muto-platform -s muto-system
    cf logs muto-operator --recent | grep '"level":"error"'
    ```

- **`Failed`**: The task failed. See `cf tasks` and `cf logs` of the runner app.

Delete the job, and then the runner app, which Muto doesn't delete:

```bash
kubectl delete agentjob test-job -n tenant-a
cf target -o muto-platform -s tenant-a
cf delete <runner-app>
cf target -o muto-platform -s muto-system     # back to the operator's space
```

If you pushed the runner app yourself, also delete the local directory `hello-app` that you created for it.

Keep the Tenant if you want to use it. Otherwise delete it too. A deleted Tenant stays in `Terminating` until you [remove its finalizer](../../api-reference/crd-types.md#deletion):

```bash
kubectl delete tenant tenant-a --wait=false
kubectl patch tenant tenant-a --type merge -p '{"metadata":{"finalizers":null}}'
```

The namespace `tenant-a` stays.

!!! warning "Delete the namespace only if the operator created it for this test"
    Deleting a namespace deletes everything in it. If `tenant-a` existed before you created the Tenant, the operator used it as it was, with everything already in it. Then keep it.

    ```bash
    kubectl get all,secrets,configmaps,pvc,agentjobs -n tenant-a     # what is in it?
    kubectl delete namespace tenant-a
    ```

### Success Indicators

- [ ] `cf app muto-operator` shows a running instance
- [ ] Health endpoint (`localhost:8081/healthz` via `cf ssh`) returns `ok`
- [ ] The Tenant is ready
- [ ] The test job reaches the phase `Succeeded`

## Scaling Muto on CloudFoundry

### Instances

Run a single operator instance. The CloudFoundry manifest doesn't turn on leader election, so additional instances would reconcile the same resources at the same time.

### Memory/Disk Adjustment

Change the values in `deploy/cf/manifest.yml` and redeploy:

```yaml
applications:
  - name: muto-operator
    memory: 1G
    disk_quota: 2G
```

Apply:

```bash
cf target -o muto-platform -s muto-system
cp deploy/cf/.profile bin/
cf push -f deploy/cf/manifest.yml -p bin/
```

## Monitoring and Logs

```bash
# Follow the logs
cf logs muto-operator

# Recent logs, errors only
cf logs muto-operator --recent | grep '"level":"error"'
```

To send the logs to another system, see [Log Forwarding](./configuration.md#log-forwarding).

## Troubleshooting

### Application won't start

Check recent logs and events:
```bash
cf logs muto-operator --recent
cf events muto-operator
```

Check the quotas. The first two commands show the names for the other two:
```bash
cf org muto-platform
cf space muto-system
cf org-quota <quota>
cf space-quota <quota>
```

Check that the buildpack is available:
```bash
cf buildpacks | grep binary
```

### Connectivity Issues

Check which outgoing connections the space allows:
```bash
cf space muto-system --security-group-rules
```

### Memory pressure

Check current usage, and look for crashes:
```bash
cf app muto-operator
cf events muto-operator
```

Increase the limit, which restarts the app:
```bash
cf scale muto-operator -m 1G
```

## Uninstall Muto

Delete your `AgentJob`s first, while the operator is running: it ends their tasks. Delete the Tenants too, and [remove their finalizers](../../api-reference/crd-types.md#deletion). Then delete the operator:

```bash
cf target -o muto-platform -s muto-system
cf delete muto-operator
```

Delete the spaces. This also deletes the runner apps in them, and everything else:

```bash
cf delete-space tenant-a -o muto-platform
cf delete-space tenant-b -o muto-platform
cf delete-space muto-system -o muto-platform
```

If nothing else uses the organization:

```bash
cf delete-org muto-platform
```

## Next Steps

- **[CloudFoundry Configuration](./configuration.md)** - Advanced CF-specific settings
- **[Production Checklist](../production-checklist.md)** - Pre-launch verification
- **[Environment Variables](../../configuration/environment-variables.md)** - Every variable the operator reads

---
