# Testing Strategy

What Muto tests at which level, and what is expected of a change. For how to write and run tests, see the [testing guides](../testing/overview.md).

## Overview

| Level | Scope | Speed | Needs | Framework |
|-------|-------|-------|-------|-----------|
| **Unit** | Functions, reconcilers and adapters with fake clients | Seconds | Go | `testing` |
| **Integration and E2E** | Reconcilers against a real Kubernetes API; CF adapter against a mock or real CF | Minutes | Docker for Kubernetes | Ginkgo, Gomega |

The integration suites in `test/integration/` are also the end-to-end tests; there is no separate E2E code.

## Unit Tests

Unit tests are next to the code. They use the standard `testing` package, and follow the [test naming conventions](./style.md#testing-naming).

This one tests the state machine of the scheduler:

```go
package scheduler_test

import (
	"testing"

	"github.com/muto-io/muto/core/agent"
	"github.com/muto-io/muto/core/scheduler"
)

func TestTransitionRejectsFinishedJob(t *testing.T) {
	got, err := scheduler.Transition(agent.PhaseSucceeded, scheduler.EventSpawned)
	if err == nil {
		t.Fatal("expected an error")
	}
	if got != agent.PhaseSucceeded {
		t.Errorf("phase = %s, want it unchanged", got)
	}
}
```

### What to Use for Dependencies

- **Platform**: Implement `scheduler.PlatformAdapter` with a small fake, see [Mocking Dependencies](../testing/unit-tests.md#mocking-dependencies)
- **Kubernetes API**: Use controller-runtime's fake client, as below
- **CF API**: Implement `cf.CFClient` with a fake, as `platform/cf/adapter_test.go` does

A reconciler test with the fake client:

```go
package reconcilers_test

import (
	"context"
	"testing"

	"github.com/muto-io/muto/platform/k8s/reconcilers"
	v1alpha1 "github.com/muto-io/muto/platform/k8s/types/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestTenantBecomesReady(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	key := types.NamespacedName{Name: "acme"}
	c := fake.NewClientBuilder().WithScheme(scheme).
		WithStatusSubresource(&v1alpha1.Tenant{}).
		WithObjects(&v1alpha1.Tenant{
			ObjectMeta: metav1.ObjectMeta{Name: key.Name},
			Spec: v1alpha1.TenantSpec{
				Namespace:     "acme-agents",
				IsolationTier: "shared",
				MessageBus:    v1alpha1.TenantBusSpec{Type: "nats"},
			},
		}).Build()

	r := &reconcilers.TenantReconciler{Client: c, Scheme: scheme}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}

	tenant := &v1alpha1.Tenant{}
	if err := c.Get(context.Background(), key, tenant); err != nil {
		t.Fatal(err)
	}
	if !tenant.Status.Ready {
		t.Error("tenant is not ready")
	}
}
```

The fake client checks neither CRD schemas nor permissions. A test can pass although the API server would reject the object, or the operator's `ClusterRole` doesn't allow the call.

### Running Unit Tests

```bash
make test-unit                                              # all, with coverage.out
go test ./core/scheduler -v                                 # one package
go test ./core/scheduler -run TestTransitionToTerminating -v  # one test
```

## Integration Tests

| Suite | Runs against |
|---|---|
| `test/integration/k8s/` | A k3s cluster that the suite starts in Docker, or your own with `MUTO_USE_EXISTING_CLUSTER=true` |
| `test/integration/cf/` | A mock CF server in the test process, or a real CF with `CF_E2E_API_URL` |

The Kubernetes suite runs the reconcilers in the test process, with administrator permissions. It doesn't start the `muto-operator` binary or its image, so mistakes in `cmd/muto-operator` and in the chart's permissions don't show up here.

```bash
make test-integration       # both suites, with go test
make test-integration-k8s   # Kubernetes only, with the Ginkgo runner
make test-integration-cf    # CloudFoundry only, with the Ginkgo runner
make test-e2e               # both, with the Ginkgo runner
```

Files need the build tag `//go:build integration`. With plain `go test`, pass `-tags integration`, otherwise nothing runs:

```bash
go test -tags integration ./test/integration/k8s -v -ginkgo.focus="AgentJob"
```

If the Kubernetes suite can't reach or start a cluster, it **skips** every spec and still passes. Check the skip count in the output.

See [Integration Tests](../testing/integration-tests.md) for an example and the suite's helpers.

### Requirements for Integration Tests

1. **Clean up**: Create objects with `createForSpec`, or remove them with `DeferCleanup`
2. **Unique names**: Specs run in parallel; use `uniqueName` for Tenants and namespaces, with a different base name in each spec. Its suffix differs between runs and processes, not between specs
3. **Wait with `Eventually`** and a timeout, not with `time.Sleep`
4. **Right place**: Kubernetes specs in `test/integration/k8s/`, CloudFoundry specs in `test/integration/cf/`

## Which Tests a Change Needs

| Change | Tests |
|---|---|
| Logic in `core/` | Unit tests |
| Reconciler or adapter | Unit tests with a fake client, and an integration spec for new behavior |
| CRD type | `make generate`, and an integration spec, because only a real API server checks the schema |
| Helm chart | `helm lint deploy/helm/muto`; `test/helm` has checks of the templates |
| Documentation | `go test ./test/docs`, which checks manifests, make targets and variable names |
| Bug fix | A test that fails without the fix |

## CI

The `CI` workflow runs lint, unit tests, build, both integration suites and Helm lint on every push, and on pull requests to `main`. The `E2E Tests` workflow runs the integration suites against kind and a real CF when platform, core or integration test code changes, and weekly. See [CI/CD Pipeline](./cicd.md).

Before you push:

```bash
make test-unit
make build
golangci-lint run ./...
```

## Coverage

```bash
make test-unit
go tool cover -func=coverage.out | tail -1    # total
go tool cover -html=coverage.out              # by line, in the browser
```

CI uploads `coverage.out` but enforces no threshold. Prefer tests for the behavior you changed over a higher number.

## Troubleshooting Tests

### Integration tests timeout

```bash
go test -tags integration ./test/integration/... -timeout 40m -v
```

### Tests pass locally but fail in CI

1. Check Go version: `go version` (must be at least the version in `go.mod`)
2. Check that the integration specs ran, and weren't skipped
3. Look at the test results that the CI run uploaded as artifacts

### Flaky tests

1. Wait for the condition with `Eventually` instead of a fixed time
2. Check for race conditions: `go test -race ./...`
3. Look for names or state shared with other specs, which run in parallel

---

## Related Documentation

- [:octicons-book-24: **Unit Tests**](../testing/unit-tests.md) - Writing unit tests
- [:octicons-book-24: **Integration Tests**](../testing/integration-tests.md) - Writing integration tests
- [:octicons-book-24: **Contributing Guide**](./contributing.md) - Contribution workflow
- [:octicons-book-24: **Debugging Guide**](./debugging.md) - Troubleshooting techniques

---
