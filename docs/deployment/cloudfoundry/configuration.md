# CloudFoundry-Specific Configuration

Advanced CloudFoundry configuration options for Muto.

## Environment Variables

CloudFoundry environment variables are set in the manifest or via `cf set-env`.

### Core Configuration

```bash
# Platform
cf set-env muto-operator MUTO_PLATFORM cf

# CF API endpoint and credentials
cf set-env muto-operator CF_API_URL https://api.cf.example.com
cf set-env muto-operator CF_USERNAME muto-service
cf set-env muto-operator CF_PASSWORD '<password>'

# Tenant isolation
cf set-env muto-operator CF_ISOLATION_TIER shared
cf set-env muto-operator CF_SHARED_ORG muto-platform
```

A `cf push` overwrites values set with `cf set-env` for any variable the manifest also lists, so change those in the manifest.

See [Environment Variables](../../configuration/environment-variables.md) for the full list. The operator reads no message bus, reconciler or resource settings.

With `shared`, each tenant needs a space named after it in `CF_SHARED_ORG`. With `dedicated`, each tenant needs an org named after it that contains a `muto-agents` space.

### Logging Configuration

Logging is configurable. The operator writes structured JSON lines to stderr by default. Set `MUTO_LOG_FORMAT` (`json`, default, or `console`) and `MUTO_LOG_LEVEL` (`debug`/`info`/`warn`/`error`, default `info`).

## Manifest Configuration

Push with `-p bin/` after copying `deploy/cf/.profile` into `bin/`. Before starting
the app, set `CF_USERNAME`, `CF_PASSWORD` and `KUBECONFIG_B64` with `cf set-env`, as
[Cluster access](https://github.com/muto-io/muto/blob/main/deploy/cf/README.md#cluster-access)
describes.

### Basic Manifest

```yaml
---
version: 1
applications:
  - name: muto-operator
    memory: 512M
    disk: 1G
    instances: 1
    stack: cflinuxfs4
    buildpack: binary_buildpack
    command: ./muto-operator
    no-route: true
    health-check-type: process
    timeout: 180
    
    env:
      MUTO_PLATFORM: cf
      KUBECONFIG: /home/vcap/app/kubeconfig
      CF_API_URL: https://api.cf.example.com
      CF_ISOLATION_TIER: shared
      CF_SHARED_ORG: muto-platform
```

### Production Manifest

```yaml
---
version: 1
applications:
  - name: muto-operator
    memory: 1G
    disk: 2G
    instances: 1  # leader election is off here
    stack: cflinuxfs4
    buildpack: binary_buildpack
    command: ./muto-operator
    no-route: true
    health-check-type: process
    timeout: 180
    
    env:
      MUTO_PLATFORM: cf
      
      KUBECONFIG: /home/vcap/app/kubeconfig
      CF_API_URL: https://api.cf.example.com
      CF_ISOLATION_TIER: shared
      CF_SHARED_ORG: muto-platform
      
      MUTO_LOG_FORMAT: json
      MUTO_LOG_LEVEL: info
    
    metadata:
      labels:
        tier: platform
        component: orchestration
```

## Service Binding

### VCAP_SERVICES

CloudFoundry injects service credentials via `VCAP_SERVICES` environment variable.

Access in code:

```go
package main

import (
    "encoding/json"
    "os"
)

type ServiceCreds struct {
    Credentials map[string]interface{} `json:"credentials"`
    Name        string                 `json:"name"`
}

func getServiceCreds(serviceName string) ServiceCreds {
    vcap := os.Getenv("VCAP_SERVICES")
    var services map[string][]ServiceCreds
    json.Unmarshal([]byte(vcap), &services)
    
    for _, service := range services[serviceName] {
        if service.Name == serviceName {
            return service
        }
    }
    return ServiceCreds{}
}
```

### User-Provided Services

Create for external services:

```bash
# NATS cluster
cf create-user-provided-service muto-nats \
  -p '{"url": "nats://user:pass@nats.example.com:4222"}'

# PostgreSQL for state
cf create-user-provided-service muto-postgres \
  -p '{"host": "pg.example.com", "port": 5432, "username": "muto", "password": "secret", "database": "muto"}'

# Credentials
cf create-user-provided-service muto-credentials \
  -p '{"admin_api_key": "key-123", "admin_username": "admin"}'
```

### Managed Services

If using CF-managed services:

```bash
# Create Postgres instance
cf create-service postgres standard muto-db

# Create Redis cache
cf create-service redis standard muto-cache

# Bind to application
cf bind-service muto-operator muto-db
cf bind-service muto-operator muto-cache
```

## Organization and Space Management

### Multi-Tenant Setup

Create isolated spaces for each tenant:

```bash
# Create organization
cf create-org customer-a

# Create spaces
cf create-space production -o customer-a
cf create-space staging -o customer-a
cf create-space dev -o customer-a

# Set quotas
cf create-space-quota production-quota -o customer-a \
  -m 100G -r 5 -s 10

cf assign-space-quota production-quota production -o customer-a
```

### RBAC Configuration

#### Organization Role Assignment

```bash
# Org manager
cf set-org-role user@customer-a.com customer-a OrgManager

# Billing manager
cf set-org-role finance@customer-a.com customer-a BillingManager
```

#### Space Role Assignment

```bash
# Space developer
cf set-space-role dev@customer-a.com customer-a production SpaceDeveloper

# Space manager
cf set-space-role ops@customer-a.com customer-a production SpaceManager

# Space auditor
cf set-space-role audit@customer-a.com customer-a production SpaceAuditor
```

## Security Configuration

### Network Policies

Define allowed traffic between apps:

```bash
# Allow muto-operator to talk to muto-nats
cf add-network-policy muto-operator muto-nats --protocol tcp --port 4222

# Allow tenant-a-worker to talk to message bus
cf add-network-policy tenant-a-worker muto-nats --protocol tcp --port 4222

# View policies
cf network-policies
```

### Security Groups

Create security group for external message bus:

```bash
cat > muto-messagebeus-sg.json <<'EOF'
[
  {
    "protocol": "tcp",
    "destination": "nats.example.com",
    "ports": "4222"
  },
  {
    "protocol": "tcp",
    "destination": "kafka.example.com",
    "ports": "9092"
  }
]
EOF

cf create-security-group muto-external muto-external-sg.json
cf bind-security-group muto-external muto-platform muto-system
```

### Route Security

Configure HTTPS for exposed routes:

```bash
# Map custom domain with SSL
cf map-route muto-operator example.com --hostname muto

# Create SSL certificate
cf create-shared-domain example.com --https-only

# Update app manifest
cf push -f manifest.yml
```

## Task Configuration

### Run Tasks Directly

Execute one-off tasks in CloudFoundry:

```bash
# Run a task
cf run-task muto-operator \
  --command="./bin/muto-migrate" \
  --name migration-task-1 \
  --memory 256M \
  --disk 512M

# Monitor task
cf tasks muto-operator
cf task muto-operator 1

# Stream task logs
cf logs muto-operator --recent
```

### Scheduled Tasks

Use Cloud Scheduler or similar for recurring tasks:

```bash
# Daily backup at 2 AM
cf create-scheduled-task muto-operator \
  --command="./bin/muto-backup" \
  --expression="0 2 * * *" \
  --name backup-daily
```

## Monitoring and Logging

### Application Metrics

CloudFoundry provides built-in metrics:

```bash
# Current metrics
cf app muto-operator

# Detailed metrics
cf app muto-operator --guid | xargs -I {} \
  curl https://api.cf.example.com/v2/apps/{}/stats
```

### Log Streaming

### Real-time logs

```bash
cf logs muto-operator
```

### Recent logs

```bash
cf logs muto-operator --recent
```

### Log Forwarding

Send logs to external system:

```bash
# Create log drain
cf create-user-provided-service logs-drain \
  -l syslog://logs.example.com:514

cf bind-service muto-operator logs-drain
cf restage muto-operator
```

## Cost Management

### Quotas and Limits

Define organization quotas:

```bash
# Create quota
cf create-quota muto-quota \
  -m 500G \
  -i 1G \
  -r 100 \
  -s 50

# Apply quota
cf set-quota muto-platform muto-quota
```

### Space Quotas

```bash
# Per-space limits
cf create-space-quota muto-space-quota \
  -m 100G \
  -i 512M \
  -r 20 \
  -s 10 \
  -o muto-platform

cf assign-space-quota muto-space-quota muto-system -o muto-platform
```

## Backup and Disaster Recovery

### Backup Configuration

```bash
# Backup manifest
cf apps > backup-apps.txt

# Export org/space config
cf export-config --path exported-config.zip

# Backup service bindings
cf services > backup-services.txt
```

### Recovery Procedure

```bash
# Restore from exported config
cf import-config exported-config.zip

# Rebind services
cf bind-service muto-operator muto-nats

# Restage application
cf restage muto-operator
```

## Troubleshooting

### Application Crashes

Check crash logs:
```bash
cf logs muto-operator --recent | grep ERROR
cf app muto-operator
# Look for exit code in event history
```

### Out of Memory

Increase memory:
```bash
cf scale muto-operator -m 1G
```

Monitor memory:
```bash
cf app muto-operator | grep memory
```

### Startup Timeout

Increase timeout in manifest:
```yaml
timeout: 300
```

Or via command:
```bash
cf update-app-manifest muto-operator --startup-timeout 300
```

### Service Connection Issues

Verify service binding:
```bash
cf services
cf service-key muto-nats default
```

Check firewall/security groups:
```bash
cf security-groups
cf running-security-groups
```

---
