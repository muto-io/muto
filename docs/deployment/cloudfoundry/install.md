# Installing Muto on CloudFoundry

Deploy Muto to a CloudFoundry environment.

## Prerequisites

### CloudFoundry Environment

- **CF CLI:** Version 7+ or later
- **CloudFoundry instance:** Version v5.0 or later
- **Admin access:** Ability to create organizations and spaces
- **Buildpacks:** Binary buildpack available in system buildpacks
- **Service broker:** Optional (for advanced integration)

### Required Tools

- **Kubernetes:** A cluster for Muto's Tenants and AgentJobs, plus `kubectl` and `helm`
- **cf CLI:** Download from [CloudFoundry CLI](https://github.com/cloudfoundry/cli/wiki/V7-cli-installer-downloads)
- **Go:** Version 1.26+ (for local development/testing)- **jq:** JSON query tool (optional, for script automation)

### Credentials and Access

- CloudFoundry API endpoint (e.g., `https://api.cf.example.com`)
- Admin username and password
- Org/space name where Muto will run

## Step 1: Prepare CloudFoundry Environment

### Log In to CloudFoundry

```bash
cf login -a https://api.cf.example.com --sso
# Or with credentials:
cf login -a https://api.cf.example.com -u admin -p password
```

Verify login:
```bash
cf whoami
cf api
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

Verify targeting:
```bash
cf target
# Output should show:
# api endpoint:   https://api.cf.example.com
# org:            muto-platform
# space:          muto-system
```

### Create Tenant Spaces

For each tenant, create a dedicated space:

```bash
cf create-space tenant-a -o muto-platform
cf create-space tenant-b -o muto-platform
```

## Step 2: Prepare Muto Application

### Clone and Build Muto

Get the source code:

```bash
git clone https://github.com/muto-io/muto.git
cd muto
```

Build the operators and applications:

```bash
GOOS=linux GOARCH=amd64 make build
```

This creates:
- `bin/muto-operator` - CloudFoundry-compatible operator
- `bin/muto-mcp` - MCP server for Claude integration

### Cluster Access and Manifest

Tenants and AgentJobs are Kubernetes objects, so the operator needs a cluster on
CloudFoundry too. Follow
[Cluster access](https://github.com/muto-io/muto/blob/main/deploy/cf/README.md#cluster-access)
to create the `muto-kubeconfig` file used in Step 4. The operator is pushed with
`deploy/cf/manifest.yml`.

The manifest uses the `dedicated` isolation tier, with an org per tenant. For the
tenant spaces created in Step 1, change these two values in it:

```yaml
      CF_ISOLATION_TIER: shared
      CF_SHARED_ORG: muto-platform
```

## Step 3: Set Up Services

### Create User-Provided Services

#### Message Bus Credentials

For NATS:

```bash
cf create-user-provided-service muto-nats -p '{"url":"nats://nats.example.com:4222"}'
```

For Kafka:

```bash
cf create-user-provided-service muto-kafka -p '{
  "brokers": ["kafka-0:9092", "kafka-1:9092"],
  "auth_type": "PLAIN",
  "username": "muto",
  "password": "secret"
}'
```

#### Credentials Service

Store operator credentials:

```bash
cf create-user-provided-service muto-credentials -p '{
  "admin_username": "admin",
  "admin_password": "secure-password",
  "api_key": "muto-api-key-123"
}'
```

### Service Registry Updates

Register services with VCAP_SERVICES:

```bash
cf env muto-operator
# View available services under VCAP_SERVICES
```

## Step 4: Deploy Muto Operator

### Push Application

Deploy to CloudFoundry:

```bash
cf target -o muto-platform -s muto-system
cp deploy/cf/.profile bin/
cf push -f deploy/cf/manifest.yml -p bin/ --no-start
cf set-env muto-operator KUBECONFIG_B64 "$(base64 < muto-kubeconfig | tr -d '\n')"
cf set-env muto-operator CF_API_URL https://api.cf.example.com
cf set-env muto-operator CF_USERNAME admin
cf set-env muto-operator CF_PASSWORD your-password
cf start muto-operator
rm muto-kubeconfig
```

Monitor deployment:

```bash
cf logs muto-operator --recent
```

The operator writes plain-text key/value lines to stderr, which `cf logs` shows as `ERR`. A successful start ends with:

```
[APP/PROC/WEB/0] ERR 2026/09/03 10:30:45 muto-operator: "level"=0 "msg"="starting muto-operator" "platform"="cf"
```

### Verify Deployment

Check application status:

```bash
cf app muto-operator
# Expected: state: started, requested state: started, instances: 1/1 running
```

Check running logs:

```bash
cf logs muto-operator --recent
```

## Step 5: MCP Server (Optional)

`muto-mcp` speaks the Model Context Protocol over stdio, so it isn't deployed to CloudFoundry. Your MCP client starts it locally, and it currently works against Kubernetes only.

## Step 6: Configure Tenants

There are no per-tenant worker manifests to write. The operator creates the runner apps itself and sets `MUTO_TENANT` and `MUTO_ROLE` on them.

With `CF_ISOLATION_TIER: shared`, each tenant needs a space in `CF_SHARED_ORG` named after the tenant (see Step 1) before its first job runs.

## Step 7: Verify Installation

### Health Checks

The operator in `deploy/cf/manifest.yml` runs without a route (`no-route: true`) and uses CF's `process` health check. Its HTTP endpoints (`:8080/metrics`, `:8081/healthz`, `:8081/readyz`) are only reachable inside the container:

```bash
cf ssh muto-operator -c 'curl -s localhost:8081/healthz'
# Expected: "ok"

cf ssh muto-operator -c 'curl -s localhost:8080/metrics | head -20'
# Expected: Prometheus metrics output
```

### Create Test Task

Create a simple agent task:

```bash
cf target -o muto-platform -s muto-system

cf run-task muto-operator \
  --command="echo 'Hello from Muto on CloudFoundry'" \
  --name test-task-1 \
  --memory=128

cf tasks muto-operator
```

### Success Indicators

- [ ] `cf app muto-operator` shows status "started"
- [ ] Health endpoint (`localhost:8081/healthz` via `cf ssh`) returns `ok`
- [ ] Test task completes successfully

## Scaling Muto on CloudFoundry

### Instances

Run a single operator instance. The CloudFoundry manifest doesn't turn on leader election, so additional instances would reconcile the same resources at the same time.

### Memory/Disk Adjustment

Update `deploy/cf/manifest.yml` and redeploy:

```yaml
applications:
  - name: muto-operator
    memory: 1G
    disk_quota: 2G
```

Apply:

```bash
cp deploy/cf/.profile bin/
cf push -f deploy/cf/manifest.yml -p bin/
```

## Monitoring and Logs

### View Live Logs

```bash
cf logs muto-operator
```

### Tail Recent Logs

```bash
cf logs muto-operator --recent
```

### Filter Logs

```bash
cf logs muto-operator --recent | grep ERROR
```

### Log Aggregation

Send logs to external system:

```bash
cf cups log-aggregator \
  -l syslog://logs.example.com:514

cf bind-service muto-operator log-aggregator
cf restage muto-operator
```

## Troubleshooting

### Application won't start

Check recent logs:
```bash
cf logs muto-operator --recent
```

Check system limits:
```bash
cf space-quota-usage
cf org-quota-usage
```

Check available buildpacks:
```bash
cf buildpacks | grep go
```

### Connectivity Issues

Verify network policies:
```bash
cf network-policies
```

Check security groups:
```bash
cf security-groups
cf running-security-groups
```

### Service binding failures

List available services:
```bash
cf services
```

Verify service credentials:
```bash
cf service-key muto-nats default
```

### Memory/CPU pressure

Check current usage:
```bash
cf app muto-operator
# Look at memory usage

cf app-events muto-operator
# Check for memory errors
```

Increase resources:
```bash
cf scale muto-operator -m 1G
```

## Uninstall Muto

### Delete Applications

```bash
cf delete muto-operator
```

### Delete Services

```bash
cf delete-service muto-nats
cf delete-service muto-kafka
cf delete-service muto-credentials
```

### Clean Up Spaces

```bash
cf delete-space muto-system
cf delete-space tenant-a
cf delete-space tenant-b
```

### Delete Organization

```bash
cf delete-org muto-platform
```

## Next Steps

- **[CloudFoundry Configuration](./configuration.md)** - Advanced CF-specific settings
- **[Production Checklist](../production-checklist.md)** - Pre-launch verification
- **[Configuration Guide](../../configuration/)** - Environment variables and tuning

---
