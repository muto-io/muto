# Testing Overview

Muto maintains high code quality through comprehensive automated testing at multiple levels.

## Testing Strategy

Muto has fast unit tests next to the code and integration suites that run against Kubernetes and CloudFoundry. The integration suites are also the end-to-end tests.

## Test Levels

### Unit Tests

Fast, focused tests for individual functions and types, written with the standard `testing` package.

```bash
make test-unit
```

**Location:** `*_test.go` next to source code

### Integration and End-to-End Tests

Ginkgo suites that run the reconcilers against a real Kubernetes API (k3s or kind) and the CF adapter against a mock or real CloudFoundry.

```bash
make test-integration   # both suites, with go test
make test-e2e           # both suites, with the Ginkgo runner (parallel)
```

**Location:** `test/integration/`

## Running Tests Locally

### Quick Tests

```bash
# Unit tests only
make test-unit
```

### Full Test Suite

```bash
# Unit + integration
make test-unit
make test-integration
```

### Platform-Specific

```bash
# Kubernetes only
make test-integration-k8s

# CloudFoundry only
make test-integration-cf
```

If the Kubernetes suite cannot reach or start a cluster, it **fails**. Set `MUTO_SKIP_WITHOUT_CLUSTER=true` to skip it instead.

## Test Coverage

View coverage report:

```bash
go test ./... -coverprofile=coverage.out
go tool cover -html=coverage.out
```

## CI/CD Pipeline

The `CI` workflow runs lint, unit tests, build, both integration suites and a Helm lint on every push and on pull requests to `main`. The `E2E Tests` workflow also runs for changes to platform, core or test code. See [CI/CD Pipeline](../development/cicd.md).

## Testing Best Practices

### 1. Test One Thing Per Test

Each test or spec verifies one behavior.

### 2. Use Meaningful Names

```go
// ✅ Good: Describes behavior
It("transitions to Running phase", func() { ... })

// ❌ Bad: Vague
It("test state", func() { ... })
```

### 3. Test Behavior, Not Implementation

Assert on what callers can observe, such as a returned value or a resource's `status.phase`, not on private fields.

### 4. Fake External Dependencies

In unit tests, implement the interface (for example `scheduler.PlatformAdapter`) with a small fake instead of using a real platform. See [Unit Tests](./unit-tests.md#mocking-dependencies).

### 5. Clean Up After Tests

Use `t.Cleanup` in unit tests and `DeferCleanup` in Ginkgo specs.

## Writing Tests

See [Unit Tests](./unit-tests.md) and [Integration Tests](./integration-tests.md).

## Troubleshooting Tests

### Tests Won't Run

```bash
# Ensure Go is installed
go version

# Ensure dependencies are downloaded
go mod download

# Run with verbose output
go test ./... -v
```

### Tests Timeout

```bash
# Increase timeout
go test ./... -timeout 40m

# Run a single unit test
go test ./core/scheduler -run TestCancelJob -v

# Run integration specs with debug output
go test -tags integration ./test/integration/k8s -v -ginkgo.focus="Tenant" -ginkgo.show-node-events
```

### Tests Fail Intermittently

**Flaky tests usually indicate:**
- Missing explicit waits (use `Eventually()` in Ginkgo specs)
- Race conditions (run with `-race`)
- Non-deterministic test data

```bash
go test -race ./...
```

### Can't Create Test Cluster

```bash
# Check Docker
docker ps

# Check kind
kind get clusters

# Recreate cluster
make kind-down
make kind-up
```

## Performance

### Optimize Unit Tests

- Minimize setup/teardown
- Use fakes instead of real platforms
- Avoid sleep, use explicit waits

### Optimize Integration Tests

- The suites already share one cluster per run
- `make test-integration-k8s` and `make test-integration-cf` run specs in parallel
- `make test-profile` shows the slowest specs ([Test Profiling](./test-profiling.md))
- [Performance Baselines](./performance-baselines.md) for job start times and their limits

## Continuous Integration

Tests run in GitHub Actions. View results:

1. **On PR:** Check "Checks" tab
2. **On main:** Check GitHub Actions history
3. **Local:** Run `make test-unit` and `make test-e2e`

All tests must pass before merging to main.

---

## Next Steps

- **[Unit Tests](./unit-tests.md)** - Writing unit tests
- **[Integration Tests](./integration-tests.md)** - Integration test guide
- **[E2E Tests](./e2e-tests.md)** - End-to-end tests
- **[Running Tests Locally](./running-locally.md)** - Local testing setup
- **[E2E Skip Conditions](./e2e-skip-conditions.md)** - When specs skip, and how to check they ran

---
