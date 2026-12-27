# Integration Tests

Comprehensive guide to writing and running integration tests for Muto. Integration tests verify that components work correctly together using real platforms (Kubernetes or CloudFoundry).

## Overview

Integration tests sit between unit tests and E2E tests:

| Aspect | Unit | Integration | E2E |
|--------|------|-------------|-----|
| **Scope** | Single function | Multiple components | Full system |
| **Speed** | Fast (ms) | Medium (s) | Slow (min) |
| **Setup** | Minimal | Requires platform | Full cluster |
| **Value** | Catch logic errors | Catch integration issues | Catch workflow issues |

In this repository the integration and E2E tests are the same suites, in `test/integration/`.

## Structure

```
test/integration/
├── k8s/                # Kubernetes suite (build tag: integration)
│   ├── suite_test.go   # Cluster, CRDs and reconcilers
│   ├── helpers_test.go
│   └── *_test.go
├── cf/                 # CloudFoundry suite
│   ├── suite_test.go
│   ├── mockserver_test.go
│   └── *_test.go
├── helpers.go
└── README.md           # What each file covers, and how to add tests
```

## Test Environment Setup

### Kubernetes

The suite sets up one cluster for the whole run, in `suite_test.go`:

- It starts a k3s cluster with testcontainers, or uses your kubeconfig if `MUTO_USE_EXISTING_CLUSTER=true`
- It installs the CRDs from `deploy/crds/`
- It runs the three reconcilers inside the test process; no operator is deployed

If it cannot reach or start a cluster, it **skips** every spec and still passes. Check the skip count in the output.

### CloudFoundry

The suite starts an in-process mock server, unless `CF_E2E_API_URL` points at a real Cloud Foundry. See the [integration test README](https://github.com/muto-io/muto/blob/main/test/integration/README.md#cloudfoundry-tests-local).

## Writing a Kubernetes Integration Test

Add a file to `test/integration/k8s/`. `k8sClient`, `uniqueName` and `createForSpec` (which deletes the object after the spec) come from the suite:

```go
//go:build integration

package k8s_test

import (
	"context"
	"time"

	v1alpha1 "github.com/muto-io/muto/platform/k8s/types/v1alpha1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var _ = Describe("My feature", func() {
	It("runs an agent job", func() {
		ctx := context.Background()
		nsName := uniqueName("my-feature")
		createForSpec(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: nsName}})

		tenant := &v1alpha1.Tenant{
			ObjectMeta: metav1.ObjectMeta{Name: uniqueName("my-tenant")},
			Spec: v1alpha1.TenantSpec{
				Namespace:     nsName,
				IsolationTier: "shared",
				MessageBus:    v1alpha1.TenantBusSpec{Type: "nats"},
			},
		}
		createForSpec(ctx, tenant)

		job := &v1alpha1.AgentJob{
			ObjectMeta: metav1.ObjectMeta{Name: "my-job", Namespace: nsName},
			Spec: v1alpha1.AgentJobSpec{
				TenantRef: tenant.Name,
				Trigger:   v1alpha1.TriggerSpec{Type: "manual"},
				Agents:    []v1alpha1.AgentRoleSpec{{Role: "worker", Image: "busybox:latest", MaxReplicas: 1}},
			},
		}
		createForSpec(ctx, job)

		Eventually(func(g Gomega) {
			updated := &v1alpha1.AgentJob{}
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(job), updated)).To(Succeed())
			g.Expect(updated.Status.Phase).To(Equal("Running"))
		}).WithTimeout(30 * time.Second).WithPolling(500 * time.Millisecond).Should(Succeed())
	})
})
```

An `AgentJob` must be created in its Tenant's `spec.namespace`.

## Writing a CloudFoundry Integration Test

See the template in the [integration test README](https://github.com/muto-io/muto/blob/main/test/integration/README.md#adding-a-cloudfoundry-e2e-test).

## Running Integration Tests

### Run All Integration Tests

```bash
# Kubernetes
make test-integration-k8s

# CloudFoundry
make test-integration-cf

# Both
make test-integration
```

### Run Specific Tests

The `-ginkgo.focus` flag selects specs by their description:

```bash
# Specs matching a description
go test -tags integration ./test/integration/k8s -v -ginkgo.focus="AgentJob"

# With custom timeout
go test -tags integration ./test/integration/... -timeout 30m -v
```

### Debug Mode

```bash
# Verbose output
go test -tags integration ./test/integration/k8s -v -ginkgo.v

# Show all node events
go test -tags integration ./test/integration/k8s -v -ginkgo.show-node-events

# Stop on first failure
go test -tags integration ./test/integration/k8s -v -ginkgo.fail-fast
```

## Best Practices

### Test Isolation

Each spec must be independent. Give cluster-scoped objects and namespaces unique names with `uniqueName`, and create them with `createForSpec` so they are removed afterwards. The suffix of `uniqueName` differs between runs and parallel processes, not between specs, so use a different base name in each spec, for example with a counter as in the existing specs. Specs run in parallel under `make test-integration-k8s`.

### Timeouts

Wait with `Eventually(...).WithTimeout(...)`, never with `time.Sleep`.

### Assertions

Add a failure message where the assertion alone does not explain itself:

```go
Expect(updated.Status.Phase).To(Equal("Succeeded"), "job should complete successfully")
```

## Troubleshooting

### Tests Timeout

```bash
# Increase timeout
go test -tags integration ./test/integration/... -timeout 40m
```

The reconcilers log nowhere by default: the suite discards controller-runtime logs. Inspect the resources instead, for example with `kubectl get agentjobs,pods -A` against the cluster in use.

### Platform Not Available

```bash
# For Kubernetes
docker ps
kind get clusters   # if you use MUTO_USE_EXISTING_CLUSTER=true

# For a real CloudFoundry
echo $CF_E2E_API_URL
```

### Flaky Tests

1. Add explicit waits for resource readiness
2. Increase timeout allowance
3. Check for race conditions: `go test -race -tags integration ./test/integration/...`

### Memory Issues

Give Docker more memory, or run the suite without parallelism:

```bash
go test -tags integration ./test/integration/k8s -v
```

---

## Related Documentation

- [:octicons-book-24: **Testing Strategy**](../development/testing-strategy.md) - Overall testing approach
- [:octicons-book-24: **Code Style Guide**](../development/style.md) - Code quality standards
- [:octicons-book-24: **Contributing Guide**](../development/contributing.md) - Contribution workflow
- [:octicons-book-24: **Development Setup**](../development/setup.md) - Environment setup

---
