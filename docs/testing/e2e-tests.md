# End-to-End (E2E) Testing Guide

## Overview

The Muto project uses comprehensive E2E tests to validate functionality across different deployment platforms:
- **Kubernetes (K8s):** Primary platform, tested against k3s or `kind` (Kubernetes in Docker)
- **Cloud Foundry (CF):** Alternative platform, tested against CF on kind or a mock CF server

The E2E tests are the integration suites in `test/integration/`; there is no separate E2E code. `make test-e2e` runs both.

E2E tests run as a separate workflow (`e2e-tests.yml`) triggered by changes to core platform code or integration tests, and weekly.

---

## Test Infrastructure

### Parallel Execution

K8s and CF E2E tests run in parallel (no job dependencies) using isolated kubeconfigs and environments.

### Kubernetes E2E Tests

**Setup:**
- In CI, a `kind` cluster created by the workflow (`MUTO_USE_EXISTING_CLUSTER=true`)
- Without that variable, the suite starts its own k3s cluster with testcontainers
- Both need a Docker daemon
- The suite installs the CRDs from `deploy/crds/` and runs the reconcilers in-process

**Environment Variables (as set in CI):**
```bash
DOCKER_HOST=unix:///var/run/docker.sock
TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE=/var/run/docker.sock
KUBECONFIG=/tmp/kubeconfig-k8s-e2e
MUTO_USE_EXISTING_CLUSTER=true
```

`MUTO_A2A_GATEWAY_IMAGE` defaults to `registry.k8s.io/pause:3.10` in the suite, a placeholder for the gateway.

**Execution:**
```bash
make test-integration-k8s
```

### Cloud Foundry E2E Tests

**Setup:**
- The `cf-e2e` job deploys [CF on kind](https://github.com/cloudfoundry/k8s-deployment) and runs the suite against it (no secrets needed)
- Without `CF_E2E_API_URL` the suite uses a mock CF server, as `ci.yml` does
- With it, a failed connection fails the run

See [test/integration/README.md](https://github.com/muto-io/muto/blob/main/test/integration/README.md#cloudfoundry-tests-local) to run against a real CF.

**Execution:**
```bash
make test-integration-cf
```

---

## Performance Baseline

These are run times of the workflows. For job start times and their limits, see [Performance Baselines](./performance-baselines.md).

**Kubernetes E2E:** Average 3:58 per run  
**CloudFoundry E2E:** About 11 minutes per run, mostly deploying CF  
**Combined Workflow:** About 11 minutes (parallel execution)

**Key Bottlenecks:**
- K8s: Kind cluster creation (~1m) + tests (~2:30) + cleanup (~0:30)
- CF: CF on kind deployment (~7m) + tests (~3m)

## Known Flakiness Issues

No Cloud Foundry anomalies are currently tracked.

---

## Running E2E Tests Locally

### Prerequisites

```bash
# Check the required tools
kind version
kubectl version --client
docker ps                              # Verify Docker daemon

# Install kind if needed
curl -Lo ./kind https://kind.sigs.k8s.io/dl/v0.20.0/kind-linux-amd64
chmod +x ./kind
sudo mv ./kind /usr/local/bin/kind
```

### Kubernetes E2E Tests

```bash
# Create kind cluster (if needed)
make kind-up

# Run tests against existing cluster
export MUTO_USE_EXISTING_CLUSTER=true
export KUBECONFIG=$HOME/.kube/config
make test-integration-k8s

# Cleanup
make kind-down
```

### Cloud Foundry E2E Tests (Mocked)

```bash
# Run with mocked infrastructure (no CF required)
make test-integration-cf

# Against a real CF (optional; admin user, see test/integration/README.md)
export CF_E2E_API_URL="https://api.your-cf.com"
export CF_E2E_USERNAME="admin"
export CF_E2E_PASSWORD="password"
make test-integration-cf
```

### Full E2E Suite

```bash
# Run both K8s and CF E2E tests
make test-e2e

# The CF suite timeout can be overridden; the K8s one is fixed at 20m in the Makefile
make test-integration-cf CF_TEST_TIMEOUT=20m
```

---

## CI/CD Integration

### Workflow Configuration

**Trigger Events:**
- Pull request with changes to:
  - `platform/**`
  - `core/**`
  - `test/integration/**`
  - `.github/workflows/e2e-tests.yml`
  - `Makefile`
  - `go.mod` or `go.sum`
- Push to `main` branch (same paths)
- Weekly schedule: Monday 2:00 AM UTC

**Timeouts (minutes):**

| Job | Job timeout | Step timeouts |
|-----|-------------|---------------|
| `k8s-e2e` | 15 | create cluster 10, run tests 10 |
| `cf-e2e` | 45 | set up CF 30, run tests 22 (`CF_TEST_TIMEOUT=20m`) |

### Artifacts

Both jobs upload their results:
- Artifacts: `k8s-test-results` and `cf-test-results`, from `test-results/<suite>/`
- Retention: 30 days
- Content: `results.log` and the Ginkgo `report.json`

---

## Test Coverage

### Kubernetes E2E Tests

**Areas Covered:**
- Tenant, AgentJob and AgentFleet resources and their reconcilers
- AgentJob lifecycle and TTL cleanup
- Multi-agent jobs, failure and stress scenarios
- Tenant isolation
- A2A gateway provisioning
- MCP tool round trip
- Tracing

**Test Files** (excerpt):
```
test/integration/k8s/
├── agentjob_lifecycle_test.go
├── a2a_gateway_test.go
├── tenant_test.go
├── isolation_test.go
├── ttl_cleanup_test.go
└── ...
```

### Cloud Foundry E2E Tests

**Areas Covered:**
- CF adapter agent lifecycle
- CF tasks: success, failure, cancellation
- Multi-agent jobs, tenant isolation, stress and cleanup
- Shared and dedicated tenancy through the adapter, and how long a short task takes
- A tenant without a space, and an image that doesn't exist (both need a real CF and are skipped on the mock)

**Test Files** (excerpt):
```
test/integration/cf/
├── e2e_adapter_test.go
├── e2e_job_lifecycle_test.go
├── e2e_isolation_test.go
├── e2e_tenancy_test.go
└── ...
```

## Troubleshooting

### Kind Cluster Issues

**Problem:** Cluster creation times out
```bash
# Solution: recreate the cluster
make kind-down
sleep 5
make kind-up
```

**Problem:** Docker socket not accessible
```bash
# Solution: Check Docker daemon
docker ps
# Ensure DOCKER_HOST is set correctly
export DOCKER_HOST=unix:///var/run/docker.sock
```

### Namespace Stuck in Terminating

**Problem:** Namespaces of an interrupted run stay in `Terminating`

The `AgentJob` and `Tenant` finalizers are removed by the reconcilers, which stop with the test process.
```bash
# Find leftover test namespaces and what is still in them
kubectl get namespaces -l muto.io/integration-test
kubectl get agentjobs -A
kubectl get tenants

# On a disposable kind cluster, start over
make kind-down
make kind-up
```

### Memory Issues

**Problem:** Kind cluster runs out of memory
```bash
# Solution: Increase Docker resource limits
# Edit Docker Desktop settings or:
docker stats  # Monitor usage
```

---

## Related Documentation

- [:octicons-book-24: **Integration Tests**](./integration-tests.md) - Integration testing guide
- [:octicons-book-24: **Testing Overview**](./overview.md) - Testing strategy
- [:octicons-book-24: **Running Tests Locally**](./running-locally.md) - Local test execution
- [:octicons-book-24: **Unit Tests**](./unit-tests.md) - Unit testing best practices

**Implementation:**
- GitHub Workflow: `.github/workflows/e2e-tests.yml`
- Test Code: `test/integration/k8s/` and `test/integration/cf/`

---
