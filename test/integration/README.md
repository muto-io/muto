# Integration Tests

Comprehensive end-to-end (e2e) test infrastructure for muto, organized by platform with separate test suites for Kubernetes and CloudFoundry.

## Quick Start

### Run K8s E2E Tests
```bash
make test-integration-k8s
```

### Run CF E2E Tests
```bash
make test-integration-cf
```

Without `CF_E2E_API_URL` the suite runs against an in-process mock server. With
it, the suite runs against that Cloud Foundry and fails if it cannot connect.
It needs an admin user (it creates a temporary org and deletes it afterwards)
and the `diego_docker` feature flag.

To run against [CF on kind](https://github.com/cloudfoundry/k8s-deployment), as
CI does:

```bash
git clone https://github.com/cloudfoundry/k8s-deployment
cd k8s-deployment
git checkout 4fcf233f64c2ce796b08809d41a5409098ab523f
make up && make login && make create-org
. temp/secrets.sh
export CF_E2E_API_URL=https://api.cf.127-0-0-1.nip.io
export CF_E2E_USERNAME=ccadmin
export CF_E2E_PASSWORD="$CC_ADMIN_PASSWORD"
export SSL_CERT_FILE="$PWD/temp/certs/ca.crt"   # Linux
cd /path/to/muto
make test-integration-cf CF_TEST_TIMEOUT=20m
```

`make down` in `k8s-deployment` removes the cluster.

### Run Both
```bash
make test-e2e
```

---

## Directory Structure

```
test/integration/
├── k8s/                           # Kubernetes e2e tests
│   ├── suite_test.go              # K8s cluster setup
│   ├── helpers_test.go            # K8s test helpers
│   ├── agentjob_lifecycle_test.go
│   ├── a2a_gateway_test.go
│   ├── failure_scenarios_test.go
│   ├── helm_deployment_test.go
│   ├── isolation_test.go
│   ├── mcp_roundtrip_test.go
│   ├── stress_testing_test.go
│   ├── tenant_test.go
│   ├── tracing_test.go
│   ├── ttl_cleanup_test.go
│   ├── k8s_multiagent_coordination_test.go
│   ├── k8s_advanced_failure_test.go
│   └── k8s_stress_comprehensive_test.go
├── cf/                            # CloudFoundry e2e tests
│   ├── suite_test.go              # CF test suite setup
│   ├── helpers_test.go            # CF test helpers: unique names
│   ├── e2e_setup_test.go          # CF connection, and helpers for spaces, apps and tasks
│   ├── e2e_adapter_test.go
│   ├── e2e_job_lifecycle_test.go
│   ├── e2e_multiagent_test.go
│   ├── e2e_failure_scenarios_test.go
│   ├── e2e_isolation_test.go
│   ├── e2e_stress_test.go
│   ├── e2e_cleanup_test.go
│   ├── mockserver_test.go
│   ├── mockserver_lifecycle_test.go
│   ├── mockclient_test.go
│   └── adapter_test.go
├── helpers.go                     # Only a comment; the helpers are in k8s/ and cf/
└── README.md                      # This file
```

---

## Kubernetes E2E Tests

Located in `test/integration/k8s/`

### Multi-Agent Coordination (`k8s_multiagent_coordination_test.go`)

Tests agent orchestration with multiple roles:

- **Coordinator and Worker Agents**: Verifies pods for both coordinator and worker roles are created and properly labeled
- **Replicas**: Verifies a job with `maxReplicas: 5` gets worker Pods
- **Message Bus Topic**: Verifies each agent Pod gets `MUTO_MESSAGEBUS_TOPIC`; no messages are exchanged
- **Role Mutual Exclusivity**: Confirms each pod has exactly one role label

### Advanced Failure Scenarios (`k8s_advanced_failure_test.go`)

Comprehensive failure handling tests:

- **Resource Constraints**: Jobs named after memory and CPU constraints get a Pod. They set no requests or limits, as `AgentJob` has no resource fields
- **Pod Lifecycle Failures**: Startup failures and recovery, long startup times, prevention of infinite restart loops
- **Concurrent Agent Failures**: Simultaneous pod failures, partial failures in multi-role jobs, job state preservation during failures

### Comprehensive Stress Testing (`k8s_stress_comprehensive_test.go`)

High-volume and concurrency tests:

- **High-Volume Job Creation**: Concurrent creation of 4 jobs with validation
- **Sequential Job Creation**: Rapid sequential creation with minimal delays
- **High Replica Counts**: Jobs with up to 3 replicas per role
- **Mixed Replica Counts**: Multi-role jobs with varying replica counts
- **Rapid Job Churn**: Create/delete cycles under stress
- **Namespace Resource Exhaustion**: Graceful handling of resource limits

### Original K8s Tests

- **Agent Job Lifecycle** (`agentjob_lifecycle_test.go`): Job creation and lifecycle
- **A2A Gateway** (`a2a_gateway_test.go`): A2A protocol integration
- **Failure Scenarios** (`failure_scenarios_test.go`): Pod eviction and cleanup
- **Helm Deployment** (`helm_deployment_test.go`): CRDs and reconcilers with resources in a separate namespace; Helm itself is not run
- **Isolation** (`isolation_test.go`): Namespace and tenant isolation
- **MCP Roundtrip** (`mcp_roundtrip_test.go`): MCP protocol testing
- **Stress Testing** (`stress_testing_test.go`): Original stress scenarios
- **Tenant Tests** (`tenant_test.go`): Tenant resource management
- **TTL Cleanup** (`ttl_cleanup_test.go`): TTL expiration and cleanup

---

## CloudFoundry E2E Tests

Located in `test/integration/cf/`

### Setup and Infrastructure (`e2e_setup_test.go`)

- **Real CF or mock**: Uses the CF at `CF_E2E_API_URL`, otherwise a mock server
- **Test Organization Management**: Creates a temporary org and a space per test
- **Adapter lifecycle** (`e2e_adapter_test.go`): Spawns, watches and terminates agents through the CF adapter

### Job Lifecycle (`e2e_job_lifecycle_test.go`)

Core job execution tests:

- **Successful Task Execution**: Create app, run task, verify SUCCEEDED state
- **Task Failure Handling**: Run failing tasks, verify FAILED state
- **Task Cancellation**: Cancel running tasks, verify terminal states
- **Concurrent Task Execution**: Run multiple tasks on same app concurrently

### Multi-Agent Coordination (`e2e_multiagent_test.go`)

Cross-role orchestration:

- **Coordinator-Worker Pattern**: Run coordinator and worker tasks, verify that all succeed
- **Worker Failure Gracefully**: Handle individual worker failures
- **Resource Constraints**: Tasks with memory and disk limits
- **Proper Scaling**: Create multiple instances of same role

### Failure Scenarios (`e2e_failure_scenarios_test.go`)

Comprehensive failure handling:

- **Task Timeout**: Handle long-running tasks and cancellation
- **Task Crashes**: Handle crashed tasks (kill -9 simulation)
- **Invalid Commands**: Non-existent command execution
- **OOM Scenarios**: Out-of-memory handling with tight resource limits
- **Concurrent Failure Storms**: Many concurrent task failures

### Tenant Isolation (`e2e_isolation_test.go`)

Multi-tenancy and security:

- **Task Isolation Between Tenants**: Verify tasks in different spaces are isolated
- **Cross-Boundary Cancellation**: Only verifies that one tenant's task keeps running; no cancellation by another tenant is attempted
- **Resource Limits Per Tenant**: Tasks with memory and disk limits succeed in both tenants' spaces; no quota is set
- **Data Leakage Prevention**: Verifies that apps with different environment variables are in different spaces; the variables aren't compared

### Stress Testing (`e2e_stress_test.go`)

High-volume and concurrency:

- **High Volume Concurrent Task Creation**: 20+ concurrent task creation
- **Rapid Submit and Cancel**: Create then immediately cancel tasks
- **Many Apps in Same Space**: Multiple concurrent app deployments
- **Failure Recovery**: Rapid failure scenario handling

### Resource Cleanup (`e2e_cleanup_test.go`)

Cleanup and TTL verification:

- **Completed Task Cleanup**: Verify task history is maintained
- **Task TTL Expiration**: Multiple task completion and cleanup cycles
- **Failed Task Cleanup**: Handle cleanup of failed tasks
- **Running Task Preservation**: Don't cleanup active tasks
- **Bulk Cleanup**: Handle many completed tasks

---

## Running Tests

### Kubernetes Tests (Local)

Run all Kubernetes e2e tests:
```bash
make test-integration-k8s
```

Or with ginkgo, started with `go run` like in the `Makefile`, so that nothing has to be installed:
```bash
go run github.com/onsi/ginkgo/v2/ginkgo -tags=integration -v ./test/integration/k8s
```

Run specific test suite:
```bash
go run github.com/onsi/ginkgo/v2/ginkgo -tags=integration -v --focus="Multi-Agent" ./test/integration/k8s
go run github.com/onsi/ginkgo/v2/ginkgo -tags=integration -v --focus="Failure" ./test/integration/k8s
go run github.com/onsi/ginkgo/v2/ginkgo -tags=integration -v --focus="Stress" ./test/integration/k8s
```

### CloudFoundry Tests (Local)

Without `CF_E2E_API_URL` the suite runs against an in-process mock server. With
it, the suite runs against that Cloud Foundry and fails if it cannot connect.
It needs an admin user (it creates a temporary org and deletes it afterwards)
and the `diego_docker` feature flag.

To run against [CF on kind](https://github.com/cloudfoundry/k8s-deployment), as
CI does:

```bash
git clone https://github.com/cloudfoundry/k8s-deployment
cd k8s-deployment
git checkout 4fcf233f64c2ce796b08809d41a5409098ab523f
make up && make login && make create-org
. temp/secrets.sh
export CF_E2E_API_URL=https://api.cf.127-0-0-1.nip.io
export CF_E2E_USERNAME=ccadmin
export CF_E2E_PASSWORD="$CC_ADMIN_PASSWORD"
export SSL_CERT_FILE="$PWD/temp/certs/ca.crt"   # Linux
cd /path/to/muto
make test-integration-cf CF_TEST_TIMEOUT=20m
```

`make down` in `k8s-deployment` removes the cluster.

#### Run CF Tests
```bash
make test-integration-cf
```

Or with ginkgo:
```bash
go run github.com/onsi/ginkgo/v2/ginkgo -tags=integration -v --focus="Lifecycle" ./test/integration/cf
go run github.com/onsi/ginkgo/v2/ginkgo -tags=integration -v --focus="Isolation" ./test/integration/cf
go run github.com/onsi/ginkgo/v2/ginkgo -tags=integration -v --focus="Stress" ./test/integration/cf
```

### Run All E2E Tests
```bash
make test-e2e
```

---

## GitHub Actions CI/CD

E2E tests run automatically via `.github/workflows/e2e-tests.yml`:

### Triggers
- **Pull Requests** - When changes affect `platform/`, `core/`, `test/integration/`, the workflow, the `Makefile` or the Go modules
- **Push to main** - For changes to the same paths
- **Weekly Schedule** - Runs every Monday at 2 AM UTC

### PR Validation

For PRs:
- **K8s tests** - Always run (required to pass)
- **CF tests** - Always run, against CF on kind created in the job (no secrets needed)

### Workflow Configuration

The workflow:
1. Checks out latest code
2. Sets up the Go version from `go.mod`
3. Runs K8s e2e tests (always)
4. Deploys CF on kind and runs the CF e2e tests against it
5. Uploads test results as artifacts (30-day retention)
6. Reports pass/fail status

---

## Makefile Targets

### New E2E Targets

```bash
make test-integration-k8s      # K8s e2e tests only (20m timeout)
make test-integration-cf       # CF e2e tests only (10m timeout)
make test-e2e                  # Both K8s and CF tests
```

### Existing Targets

```bash
make test-integration          # All integration tests (backward compatible)
make test-unit                 # Unit tests with coverage
```

---

## Test Coverage Matrix

| Scenario | K8s | CF | Notes |
|----------|-----|-----|-------|
| Agent Job Lifecycle | ✓ | ✓ | Create, run, complete |
| Multi-Agent Coordination | ✓ | ✓ | Multiple roles |
| Failure Scenarios | ✓ | ✓ | K8s: Pod deletion and eviction. CF: crashes, timeouts, OOM |
| Tenant Isolation | ✓ | ✓ | Separate namespaces or spaces |
| Resource Constraints | - | ✓ | Memory and disk limits of CF tasks |
| Concurrent Operations | ✓ | ✓ | High-volume testing |
| Stress Testing | ✓ | ✓ | Job churn, rapid cycling |
| Resource Cleanup | ✓ | ✓ | TTL, completion cleanup |

---

## Test Helpers

Each suite has its own helpers.

`k8s/helpers_test.go`:

- `K8sTestHelper`: Generates unique namespace names
- `uniqueName`: Adds a suffix that differs for every run
- `createForSpec`: Creates an object and deletes it when the spec ends
- `deleteAndWait`: Deletes an object and waits until it is gone

`k8s/suite_test.go`:

- `waitForPhase`: Waits until a job reaches a phase

`cf/helpers_test.go`:

- `CFTestHelper`: Generates unique space and tenant names

`cf/e2e_setup_test.go`:

- `testSpace`: Returns a space in the test org, and creates it on a real CF
- `pushApp`: Pushes an app and waits for staging
- `WaitForTaskState`: Waits until a task reaches a state

---

## Contributing New Tests

### Adding a Kubernetes E2E Test

Create a new file in `test/integration/k8s/` following this template:

```go
//go:build integration

package k8s_test

import (
	"context"
	"fmt"
	"time"

	v1alpha1 "github.com/muto-io/muto/platform/k8s/types/v1alpha1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var _ = Describe("My Feature", func() {
	ctx := context.Background()
	var testCounter int

	Describe("my test suite", func() {
		var (
			nsName string
			tenant *v1alpha1.Tenant
		)

		BeforeEach(func() {
			testCounter = nextCounter(&testCounter)
			nsName = uniqueName(fmt.Sprintf("my-feature-%d", testCounter))
			createForSpec(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: nsName}})

			tenant = &v1alpha1.Tenant{
				ObjectMeta: metav1.ObjectMeta{Name: uniqueName(fmt.Sprintf("my-tenant-%d", testCounter))},
				Spec: v1alpha1.TenantSpec{
					Namespace:     nsName,
					IsolationTier: "shared",
					MessageBus:    v1alpha1.TenantBusSpec{Type: "nats"},
				},
			}
			createForSpec(ctx, tenant)
		})

		It("should do something", func() {
			job := &v1alpha1.AgentJob{
				ObjectMeta: metav1.ObjectMeta{Name: "test-job", Namespace: nsName},
				Spec: v1alpha1.AgentJobSpec{
					TenantRef: tenant.Name,
					Trigger:   v1alpha1.TriggerSpec{Type: "manual"},
					Agents: []v1alpha1.AgentRoleSpec{
						{Role: "worker", Image: "busybox:latest", MaxReplicas: 1},
					},
					MessageBus:         v1alpha1.JobBusSpec{Topic: fmt.Sprintf("tenant.%s.test", tenant.Name)},
					TTLAfterCompletion: 60,
				},
			}
			createForSpec(ctx, job)

			Eventually(func(g Gomega) {
				updated := &v1alpha1.AgentJob{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{
					Name: "test-job", Namespace: nsName,
				}, updated)).To(Succeed())
				g.Expect(updated.Status.Phase).To(Equal("Running"))
			}).WithTimeout(30 * time.Second).WithPolling(500 * time.Millisecond).Should(Succeed())
		})
	})
})
```

#### Available K8s Globals (from `suite_test.go`)

```go
var (
	cfg          *rest.Config              // Kubernetes REST config
	k8sClient    client.Client             // Kubernetes client
	testEnv      *envtest.Environment      // Test environment
	cancelMgr    context.CancelFunc        // Manager context cancellation
	k3sContainer *tck3s.K3sContainer       // k3s container instance
)

func waitForPhase(t GinkgoTInterface, ctx context.Context, name, namespace, phase string, timeout time.Duration)
```

#### K8s Test Best Practices

**Use unique names** - Specs run in parallel processes, so a counter alone isn't unique. `uniqueName` adds a suffix for the run and the process, and the counter tells the specs apart:
```go
testCounter = nextCounter(&testCounter)
nsName := uniqueName(fmt.Sprintf("my-test-%d", testCounter))
```

**Clean up resources** - Create them with `createForSpec`, which deletes them when the spec ends. This includes Tenants, which are not removed with their namespace:
```go
createForSpec(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: nsName}})
```

**Use Eventually for async checks** - Don't use `time.Sleep`:
```go
Eventually(func(g Gomega) {
	// Check condition
}).WithTimeout(30 * time.Second).WithPolling(500 * time.Millisecond).Should(Succeed())
```

**Find agent Pods by label** - Muto sets these labels on them; don't set them yourself:
```yaml
metadata:
  labels:
    muto.io/job: my-job
    muto.io/role: worker
    muto.io/tenant: my-tenant
```

---

### Adding a CloudFoundry E2E Test

Create a new file in `test/integration/cf/` following this template:

```go
//go:build integration

package cf_test

import (
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/muto-io/muto/platform/cf"
)

var _ = Describe("My CF Feature", func() {
	Describe("my test suite", func() {
		var (
			spaceGUID  string
			tenantName string
		)

		BeforeEach(func() {
			tenantName = cfHelper.NextTenant()
			spaceGUID = testSpace(cfHelper.NextSpace())
		})

		It("should do something", func() {
			appReq := cf.PushRequest{
				Name:        fmt.Sprintf("test-app-%s", tenantName),
				SpaceGUID:   spaceGUID,
				DockerImage: "busybox:latest",
			}

			app, err := pushApp(ctx, appReq) // waits for staging
			Expect(err).NotTo(HaveOccurred())

			taskReq := cf.TaskRequest{
				Name:    fmt.Sprintf("%s-task", tenantName),
				Command: "echo 'test'",
			}

			task, err := cfCluster.Client.RunTask(ctx, app.GUID, taskReq)
			Expect(err).NotTo(HaveOccurred())

			err = WaitForTaskState(ctx, cfCluster.Client, task.GUID, "SUCCEEDED", taskTimeout)
			Expect(err).NotTo(HaveOccurred())
		})
	})
})
```

#### Available CF Globals (from `suite_test.go`, `helpers_test.go` and `e2e_setup_test.go`)

```go
var (
	cfCluster      *CFCluster              // CF cluster instance
	cfTestOrgGUID  string                  // Test organization GUID
	cfHelper       *CFTestHelper           // Helper for test resources
	ctx            context.Context         // Test context
)

type CFTestHelper struct {
	Counter      int
	OrgName      string
	SpacePrefix  string
	AppPrefix    string
}

func (h *CFTestHelper) NextSpace() string      // Unique space name
func (h *CFTestHelper) NextTenant() string     // Unique tenant name

func WaitForTaskState(ctx context.Context, client cf.CFClient, taskGUID, targetState string, timeout time.Duration) error
```

#### CF Test Best Practices

**Create your own space** - `testSpace` works on both the mock and a real CF:
```go
BeforeEach(func() {
	spaceGUID = testSpace(cfHelper.NextSpace())
})
```

**Generate unique names** - Use the helper:
```go
spaceName := cfHelper.NextSpace()   // e.g. "muto-test-1000001"
tenantName := cfHelper.NextTenant() // e.g. "tenant-1000002", from the same counter
```

**Use Docker images** - Always specify images:
```go
DockerImage: "busybox:latest"
```

**Set resource constraints** - Test with realistic limits:
```go
taskReq := cf.TaskRequest{
	Name:       "constrained-task",
	Command:    "my-command",
	MemoryInMB: 128,
	DiskInMB:   512,
}
```

**Wait for async operations** - Use the wait helper:
```go
err := WaitForTaskState(ctx, cfCluster.Client, task.GUID, "SUCCEEDED", 30*time.Second)
Expect(err).NotTo(HaveOccurred())
```

---

## Test Naming Conventions

### File Names
- K8s: Descriptive names like `k8s_multiagent_coordination_test.go`
- CF: Prefixed with `e2e_` like `e2e_failure_scenarios_test.go`

### Test Descriptions
```go
Describe("Feature Category", func() {
	Describe("specific scenario", func() {
		It("should do something specific", func() {
			// test implementation
		})
	})
})
```

Example:
```
Describe("K8s Multi-Agent Coordination")
  Describe("multi-agent job orchestration")
    It("should coordinate coordinator and worker agents")
```

---

## Debugging Tests

### K8s Test Issues

**Test hangs on pod creation:**
```bash
# Check if k3s cluster is running
docker ps | grep k3s

# Increase timeout
go run github.com/onsi/ginkgo/v2/ginkgo -tags=integration -timeout 30m ./test/integration/k8s
```

**Check pod status:**
```bash
Eventually(func(g Gomega) {
	podList := &corev1.PodList{}
	g.Expect(k8sClient.List(ctx, podList,
		client.InNamespace(nsName),
	)).To(Succeed())
	for _, pod := range podList.Items {
		GinkgoWriter.Printf("Pod %s: %s\n", pod.Name, pod.Status.Phase)
	}
}).Should(Succeed())
```

### CF Test Issues

**Suite cannot connect to CF:**
```bash
# Ensure environment variables are set
echo $CF_E2E_API_URL
echo $CF_E2E_USERNAME
echo $CF_E2E_PASSWORD

# Check CF connectivity
curl -k $CF_E2E_API_URL/v3/organizations
```

**Task never completes:**
```bash
taskState, err := cfCluster.Client.GetTask(ctx, task.GUID)
Expect(err).NotTo(HaveOccurred())
GinkgoWriter.Printf("Task state: %s\n", taskState.State)
```

---

## Troubleshooting

### K8s Tests Fail

```bash
# Check if k3s cluster is running
docker ps | grep k3s

# Check test logs
make test-integration-k8s 2>&1 | tail -100

# Run single test
go run github.com/onsi/ginkgo/v2/ginkgo -tags=integration -v --focus="lifecycle" ./test/integration/k8s
```

### CF Tests Use the Mock

The suite uses the mock server whenever `CF_E2E_API_URL` is unset:

```bash
echo $CF_E2E_API_URL
```

### Timeout Issues

Tests have default timeouts. To increase:
```bash
# K8s: Increase pod startup timeout
go run github.com/onsi/ginkgo/v2/ginkgo -tags=integration -timeout 30m ./test/integration/k8s

# CF: Increase the suite timeout
make test-integration-cf CF_TEST_TIMEOUT=30m
```

---

## Submitting New Tests

1. **Create tests** - Add files to appropriate folder (k8s/ or cf/)
2. **Follow patterns** - Use existing tests as templates
3. **Test locally** - Verify tests pass before pushing
4. **Create PR** - GitHub Actions will validate automatically
5. **Address feedback** - Fix any issues flagged by CI

---

## Test Categories

When adding tests, consider which category they fit:

- **Lifecycle** - Job/task creation and completion
- **Multi-Agent** - Role coordination and communication
- **Failure** - Error handling and recovery
- **Isolation** - Tenant/platform separation
- **Stress** - High-volume and concurrency scenarios
- **Cleanup** - Resource cleanup and TTL

Reference existing tests in these categories for patterns.

---

## Environment Variables

### CF Tests Only
```
CF_E2E_API_URL          # CloudFoundry API endpoint (unset: mock server)
CF_E2E_USERNAME         # CF admin username
CF_E2E_PASSWORD         # CF admin password
```

### K8s Tests
- Uses existing `testcontainers` k3s setup from suite_test.go
- No additional environment variables required

---

## References

- [Ginkgo Testing Framework](https://onsi.github.io/ginkgo/)
- [Testcontainers Go](https://golang.testcontainers.org/)
- [CloudFoundry Go Client](https://github.com/cloudfoundry/go-cfclient)
- [Muto Platform Adapters](../../platform/)
