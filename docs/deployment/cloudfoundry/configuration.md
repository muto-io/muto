# CloudFoundry-Specific Configuration

Configuration of Muto on CloudFoundry, and of the orgs and spaces its agents run in.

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

# The operator reads the variables when it starts
cf restart muto-operator
```

The next `cf push` sets the variables in the manifest back to the values there. Change those in the manifest too, and use `cf set-env` alone only for credentials.

See [Environment Variables](../../configuration/environment-variables.md) for the full list. The operator reads no message bus, reconciler or resource settings.

With `shared`, each tenant needs a space named after it in `CF_SHARED_ORG`. With `dedicated`, each tenant needs an org named after it that contains a `muto-agents` space.

### Logging Configuration

The operator writes structured JSON lines to stdout by default. Set `MUTO_LOG_FORMAT` (`json`, default, or `console`) and `MUTO_LOG_LEVEL` (`debug`/`info`/`warn`/`error`, default `info`).

## Manifest Configuration

Build the binary with `GOOS=linux GOARCH=amd64 make build`, copy `deploy/cf/.profile` into `bin/`, and push with `-p bin/`. Before starting the app, set `CF_USERNAME`, `CF_PASSWORD` and `KUBECONFIG_B64` with `cf set-env` rather than committing them to a manifest. [Cluster access](https://github.com/muto-io/muto/blob/main/deploy/cf/README.md#cluster-access) describes how to create the kubeconfig, and [Step 4](./install.md#step-4-deploy-muto-operator) of the installation shows all commands.

### Basic Manifest

`deploy/cf/manifest.yml` is ready to use. This variant sets the CF API address and the `shared` tier too:

```yaml
---
version: 1
applications:
  - name: muto-operator
    memory: 512M
    disk_quota: 1G
    instances: 1  # leader election is off here
    stack: cflinuxfs4
    buildpacks:
      - binary_buildpack
    command: ./muto-operator
    no-route: true
    health-check-type: process

    env:
      MUTO_PLATFORM: cf
      KUBECONFIG: /home/vcap/app/kubeconfig  # written by .profile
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
    disk_quota: 2G
    instances: 1  # leader election is off here
    stack: cflinuxfs4
    buildpacks:
      - binary_buildpack
    command: ./muto-operator
    no-route: true
    health-check-type: process

    env:
      MUTO_PLATFORM: cf
      KUBECONFIG: /home/vcap/app/kubeconfig  # written by .profile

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

The operator uses no services: it stores nothing in a database, doesn't connect to a message bus, and doesn't read `VCAP_SERVICES`. Services are for your agents.

Muto creates no bindings either. Push the [runner app](https://github.com/muto-io/muto/blob/main/deploy/cf/README.md#agent-runner-apps) of a role yourself and bind the service to it. For the role `worker` of the tenant `tenant-a`, in the directory with the agent's code:

```bash
cf target -o muto-platform -s tenant-a

# A service outside of CloudFoundry
cf create-user-provided-service tenant-a-nats \
  -p '{"url": "nats://user:pass@nats.example.com:4222"}'

cf push muto-tenant-a-worker --task     # CF CLI v8
cf bind-service muto-tenant-a-worker tenant-a-nats
```

To bind a managed service, create it with `cf create-service`. `cf marketplace` lists what your platform offers.

The agent finds the credentials in `VCAP_SERVICES`. In Go:

```go
package agent

import (
	"encoding/json"
	"fmt"
	"os"
)

type service struct {
	Name        string         `json:"name"`
	Credentials map[string]any `json:"credentials"`
}

// credentials returns the credentials of the service instance with this name.
func credentials(name string) (map[string]any, error) {
	// The keys are the kinds of service, such as "user-provided"
	var kinds map[string][]service
	if err := json.Unmarshal([]byte(os.Getenv("VCAP_SERVICES")), &kinds); err != nil {
		return nil, fmt.Errorf("read VCAP_SERVICES: %w", err)
	}
	for _, services := range kinds {
		for _, s := range services {
			if s.Name == name {
				return s.Credentials, nil
			}
		}
	}
	return nil, fmt.Errorf("service %q is not bound", name)
}
```

## Organization and Space Management

Muto creates no orgs, spaces, quotas or roles.

### Multi-Tenant Setup

Create what the isolation tier needs for each tenant:

```bash
# CF_ISOLATION_TIER=shared
cf create-space tenant-a -o muto-platform

# CF_ISOLATION_TIER=dedicated
cf create-org tenant-a
cf create-space muto-agents -o tenant-a
```

### Roles

The account in `CF_USERNAME` needs the role Space Developer in the space of every tenant:

```bash
cf set-space-role muto-service muto-platform tenant-a SpaceDeveloper
```

Give the users of a tenant roles only in their own space. A Space Developer can see and change the runner apps and tasks there:

```bash
cf set-space-role dev@customer-a.com muto-platform tenant-a SpaceDeveloper
cf set-space-role audit@customer-a.com muto-platform tenant-a SpaceAuditor
```

### Quotas

A quota for a tenant's space limits the memory its agents can use. When it is used up, new agents wait and their jobs stay `Pending`:

```bash
cf target -o muto-platform
cf create-space-quota tenant-quota -m 10G -i 1G -s 10
cf set-space-quota tenant-a tenant-quota
```

An org quota limits all spaces of an org together:

```bash
cf create-org-quota muto-quota -m 500G -i 1G -r 100 -s 50
cf set-org-quota muto-platform muto-quota
```

## Security Configuration

### Security Groups

Agents need outgoing access to the services they use. The operator doesn't connect to a message bus. A security group takes IP addresses or ranges, not host names:

```bash
cat > muto-external-sg.json <<'EOF'
[
  {
    "protocol": "tcp",
    "destination": "203.0.113.20",
    "ports": "4222",
    "description": "NATS"
  },
  {
    "protocol": "tcp",
    "destination": "203.0.113.32/29",
    "ports": "9092",
    "description": "Kafka"
  }
]
EOF

cf create-security-group muto-external muto-external-sg.json
cf bind-security-group muto-external muto-platform --space tenant-a
```

### Routes

The operator serves metrics and health checks without authentication, and has no route (`no-route: true`). Don't map one.

## Tasks

Each agent is a task of its role's runner app. Look at them in the tenant's space:

```bash
cf target -o muto-platform -s tenant-a
cf apps                                # find the runner app
cf tasks <runner-app>
cf task <runner-app> <task-id>
cf logs <runner-app> --recent
```

To stop a job, delete its `AgentJob`. If you end a task yourself with `cf terminate-task`, its job becomes `Failed`.

Muto runs no jobs on a schedule. Create the `AgentJob` from a scheduler you already have, see [Scheduling Agent Jobs](../../usage/scheduling-agent-jobs.md).

## Monitoring and Logging

### Application Metrics

```bash
# CPU, memory and disk of the operator
cf app muto-operator

# The same as JSON
cf curl "/v3/apps/$(cf app muto-operator --guid)/processes/web/stats"

# Muto's own metrics, in the Prometheus format
cf ssh muto-operator -c 'curl -s localhost:8080/metrics'
```

See [Monitoring and Observability](../../operations/monitoring-observability.md) for what the metrics mean.

### Logs

```bash
cf logs muto-operator             # follow
cf logs muto-operator --recent
```

### Log Forwarding

Send logs to external system:

```bash
# Create log drain
cf create-user-provided-service logs-drain \
  -l syslog://logs.example.com:514

cf bind-service muto-operator logs-drain
```

A service instance belongs to one space. For the agents' logs, create a drain in the tenant's space and bind it to the runner apps.

## Backup and Recovery

The operator app stores nothing, so there is nothing in it to back up. Keep the manifest in version control and the credentials in a secret store. To recover the app, [build it and create its kubeconfig](./install.md#step-2-prepare-muto-application), then [deploy it](./install.md#step-4-deploy-muto-operator).

The state of Tenants and jobs is in the Muto resources, see [Backup and Recovery](../../operations/backup-recovery.md).

## Troubleshooting

### Application Crashes

```bash
cf events muto-operator           # crashes, with their exit code
cf logs muto-operator --recent | grep '"level":"error"'
```

### Out of Memory

`cf app muto-operator` shows the memory in use. To raise the limit, which restarts the app:

```bash
cf scale muto-operator -m 1G
```

Change it in the manifest too, otherwise the next push sets it back.

### An Agent Can't Reach a Service

```bash
cf target -o muto-platform -s tenant-a
cf services                              # is the service bound to the runner app?
cf env <runner-app>                      # shows VCAP_SERVICES, with the credentials
cf space tenant-a --security-group-rules # is the address allowed?
```

---
