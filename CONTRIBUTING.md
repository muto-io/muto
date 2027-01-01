# Contributing to Muto

Thank you for your interest in contributing to Muto! This document outlines our contribution guidelines and review process.

## Code of Conduct

We are committed to providing a welcoming and inclusive environment for all contributors. Please review and abide by our [Code of Conduct](docs/development/contributing.md#code-of-conduct).

## Getting Started

1. Fork the repository
2. Clone your fork: `git clone https://github.com/<your-username>/muto.git`
3. Create a feature branch: `git checkout -b feature/your-feature-name`
4. Make your changes and commit with clear messages
5. Push to your fork and open a Pull Request

## Development Workflow

### Prerequisites

- Go 1.27+
- Docker
- kind (Kubernetes in Docker)
- kubectl

### Running Tests

Muto has a comprehensive test suite covering unit tests, integration tests, and end-to-end tests across multiple platforms.

#### Quick Start

```bash
# Unit tests
make test-unit

# Kubernetes E2E tests (requires Docker and testcontainers)
make test-integration-k8s

# Cloud Foundry E2E tests (mock server unless CF_E2E_API_URL is set)
make test-integration-cf

# All tests
make test-e2e
```

#### Detailed Test Instructions

See [test/integration/README.md](test/integration/README.md) for comprehensive testing documentation including:
- Detailed Kubernetes and Cloud Foundry test setup
- How to add new tests
- Test debugging and troubleshooting
- Timeout configuration

## Review Process & Team Structure

For detailed information about:
- **Review SLAs and expectations**: See [Team Onboarding Guide - Review Process](docs/team/onboarding.md#review-process)
- **Team structure and responsibilities**: See [Team Onboarding Guide - Team Structure](docs/team/onboarding.md#team-structure-overview)
- **Code ownership and CODEOWNERS**: See [Team Onboarding Guide - Code Ownership](docs/team/onboarding.md#code-ownership-and-codeowners)
- **Dependabot workflow**: See [Team Onboarding Guide - Understanding Dependabot](docs/team/onboarding.md#understanding-dependabot)
- **Escalation procedures**: See [Team Onboarding Guide - Escalation Path](docs/team/onboarding.md#escalation-path)

**Quick reference**: Pull requests are reviewed by code owners from our team structure. One approving review is required before merge; GitHub doesn't require it to come from a code owner. Expected response time is within 4 hours during business hours, or next business day outside business hours.

## Pull Request Guidelines

### Before Submitting

- Ensure all tests pass locally: `make test-e2e`
- Keep commits focused and logically organized
- Write clear, descriptive commit messages
- Update documentation if your changes affect user-facing behavior

### PR Description

Include the following in your PR description:

- **What**: Brief summary of the change
- **Why**: Motivation and context for the change
- **How**: Key implementation details (if non-obvious)
- **Testing**: How to verify the change works
- **Checklist**:
  - [ ] Tests pass locally
  - [ ] Documentation updated (if applicable)
  - [ ] No breaking changes (or clearly documented if intentional)

### Commit Messages

Follow conventional commits format:

```
type(scope): subject

body

footer
```

Examples:
- `feat: Add priority queue support`
- `fix: Resolve pod reconciliation race condition`
- `docs: Update AgentJob CRD examples`
- `feat: Bump sigs.k8s.io/controller-runtime`

## E2E Test Infrastructure

Muto features a comprehensive end-to-end test infrastructure supporting multiple platforms:

### Kubernetes (K8s) Testing

Tests located in `test/integration/k8s/` validate Muto's Kubernetes platform adapter:

- **Multi-Agent Coordination**: Jobs with multiple roles and replicas, and the message bus topic variable; no messages are exchanged
- **Failure Scenarios**: Pod lifecycle failures and concurrent failure handling
- **Stress Testing**: High-volume job creation, concurrent operations, and resource exhaustion scenarios
- **Core Lifecycle**: Job creation, execution, completion, and resource cleanup

#### Running K8s Tests

```bash
# Run all K8s tests
make test-integration-k8s

# Run specific tests
go test -tags integration ./test/integration/k8s -v -timeout 20m -ginkgo.focus="Multi-Agent"
go test -tags integration ./test/integration/k8s -v -timeout 20m -ginkgo.focus="Failure"
go test -tags integration ./test/integration/k8s -v -timeout 20m -ginkgo.focus="Stress"
```

The K8s test suite uses testcontainers to spin up a k3s cluster automatically. If the Kubernetes suite cannot reach or start a cluster, it **fails**. Set `MUTO_SKIP_WITHOUT_CLUSTER=true` to skip it instead.

### Cloud Foundry (CF) Testing

Tests located in `test/integration/cf/` validate Muto's Cloud Foundry platform adapter:

- **Job Lifecycle**: Task creation, execution, and completion handling
- **Multi-Agent Coordination**: Tasks for several roles
- **Failure Scenarios**: Timeouts, crashes, and out-of-memory conditions
- **Tenant Isolation**: Tasks of different tenants run in separate spaces
- **Stress Testing**: High-volume concurrent operations

#### Running CF Tests

```bash
make test-integration-cf
```

This uses a mock CF API. To run against a real Cloud Foundry, including CF on
kind, see [test/integration/README.md](test/integration/README.md#cloudfoundry-tests-local).

### Test Helpers and Utilities

Each suite has its own helpers.

Kubernetes, in `test/integration/k8s/helpers_test.go`:

- **`uniqueName`**: Adds a suffix that is unique to the test run
- **`createForSpec`**: Creates an object and deletes it when the spec ends
- **`K8sTestHelper`**: Generates unique namespace names

Cloud Foundry, in `test/integration/cf/helpers_test.go` and `e2e_setup_test.go`:

- **`CFTestHelper`**: Generates unique space and tenant names
- **`testSpace`**: Creates a space on the mock or the real CF
- **`WaitForTaskState`**: Waits until a task has a given state

To wait for a condition, use Gomega's `Eventually`.

See [test/integration/README.md](test/integration/README.md) for complete test infrastructure documentation including templates for adding new tests.

## CI/CD Workflow

Muto uses GitHub Actions to automate testing, building, and deployment processes.

### Workflow Overview

**File:** `.github/workflows/ci.yml`

The CI workflow has these jobs:

1. **Lint** - Code style validation using `golangci-lint`
2. **Unit Tests** - Fast unit test suite with coverage reporting
3. **Build** - Compilation of the binaries
4. **Kubernetes Integration Tests** - Full K8s platform adapter validation
5. **Cloud Foundry Integration Tests** - CF platform adapter validation against a mock CF API
6. **Helm Lint** - Chart syntax validation
7. **CI Health Script Tests** - Tests of the scripts for the [CI health dashboard](docs/operations/ci-health.md)

#### Triggers

- **Pull Requests** - When PR targets main branch
- **All Branches** - On every push

### Test Artifact Retention

- Test results are uploaded as GitHub artifacts
- Retention period: 30 days
- Accessible via Actions tab on pull request or branch view

### E2E Test Workflow

**File:** `.github/workflows/e2e-tests.yml`

Dedicated workflow for end-to-end testing:

- **Triggers**: PRs and pushes to `main` that change `platform/`, `core/`, `test/integration/`, the workflow, the `Makefile` or the Go modules, and a weekly schedule
- **K8s Tests**: Always run, against a kind cluster created in the job
- **CF Tests**: Always run, against CF on kind created in the job (no secrets needed)

### Local CI Simulation

To verify your changes pass CI locally:

```bash
# Run linter
golangci-lint run ./...

# Run all tests
make test-unit
make test-e2e

# Verify build
make build

# Lint Helm chart
helm lint deploy/helm/muto
```

## Dependabot Automation

Muto uses GitHub Dependabot to keep dependencies current and secure. See [Team Onboarding Guide - Understanding Dependabot](docs/team/onboarding.md#understanding-dependabot) for:

- How Dependabot creates and manages pull requests
- Automatic approval and auto-merge of patch and minor updates
- Manual review process for major version updates
- Security update handling
- Troubleshooting common Dependabot scenarios

**Configuration file:** `.github/dependabot.yml`

## Team Structure & Code Ownership

See [Team Onboarding Guide - Team Structure Overview](docs/team/onboarding.md#team-structure-overview) for detailed team organization, responsibilities, and code ownership information.

The authoritative code ownership configuration is at [.github/CODEOWNERS](.github/CODEOWNERS).

## Testing Best Practices

### General Guidelines

1. **Test Before Submitting** - Run the full test suite before opening a PR:
   ```bash
   make test-e2e
   ```

2. **Write Focused Tests** - Each test should verify one behavior
   - Avoid testing multiple concerns in one test
   - Use descriptive test names that explain what is being verified
   - Keep test setup minimal and focused

3. **Use Table-Driven Tests** - For multiple similar scenarios in unit tests:
   ```go
   testCases := []struct {
       input    string
       expected string
   }{
       {"case1", "result1"},
       {"case2", "result2"},
   }
   for _, tc := range testCases {
       t.Run(tc.input, func(t *testing.T) {
           // test logic
       })
   }
   ```

### Unit Test Best Practices

- **Isolation**: Mock external dependencies (HTTP, databases, message buses)
- **Deterministic**: Tests should always produce the same result
- **Fast**: Unit tests should complete in milliseconds
- **Coverage**: Aim for meaningful coverage; prioritize critical paths over coverage numbers
- **No Sleeps**: Use conditional polling instead of `time.Sleep()` in tests

### Integration Test Best Practices

#### Kubernetes Tests

- **Unique Namespaces**: Always use unique namespaces per test to avoid conflicts. The suite runs in parallel processes, so a counter alone isn't unique. `uniqueName` alone isn't either: its suffix differs between runs and processes, not between specs. Use both:
  ```go
  testCounter = nextCounter(&testCounter)
  nsName := uniqueName(fmt.Sprintf("my-feature-%d", testCounter))
  ```

- **Clean Up Resources**: Create objects with `createForSpec`, which deletes them when the spec ends:
  ```go
  createForSpec(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: nsName}})
  ```

- **Use Eventually for Async Operations**: Don't use `time.Sleep()` for async verification:
  ```go
  Eventually(func(g Gomega) {
      job := &v1alpha1.AgentJob{}
      g.Expect(k8sClient.Get(ctx, key, job)).To(Succeed())
      g.Expect(job.Status.Phase).To(Equal("Running"))
  }).WithTimeout(30 * time.Second).Should(Succeed())
  ```

- **Find Agent Pods by Label**: Muto sets these labels on them. Don't set them yourself:
  ```yaml
  labels:
    muto.io/job: my-job
    muto.io/role: worker
    muto.io/tenant: my-tenant
  ```

#### Cloud Foundry Tests

- **Create Your Own Space**: `testSpace` works on both the mock and a real CF:
  ```go
  spaceGUID = testSpace(cfHelper.NextSpace())
  ```

- **Generate Unique Names**: Use the CF test helper to generate unique resource names:
  ```go
  spaceName := cfHelper.NextSpace()    // → e.g. "muto-test-1000001"
  tenantName := cfHelper.NextTenant()  // → e.g. "tenant-1000002", from the same counter
  ```

- **Use Docker Images**: Always specify container images:
  ```go
  DockerImage: "busybox:latest"
  ```

- **Set Resource Constraints**: Test with realistic resource limits:
  ```go
  taskReq := cf.TaskRequest{
      Name:       "constrained-task",
      Command:    "my-command",
      MemoryInMB: 128,
      DiskInMB:   512,
  }
  ```

### CI/CD Best Practices

1. **Local Testing** - Always run `make test-e2e` before pushing
2. **Clear Commit Messages** - Use conventional commit format for clarity
3. **Minimal Changes** - Keep PRs focused; split large changes into multiple PRs
4. **Test Artifact Review** - Check uploaded test artifacts if tests fail in CI
5. **Address Failures Promptly** - Fix CI failures quickly to maintain code quality

### Test Naming Conventions

#### File Names
- K8s: Descriptive like `k8s_multiagent_coordination_test.go`
- CF: Prefixed with `e2e_` like `e2e_failure_scenarios_test.go`

#### Test Descriptions
```go
Describe("Feature Category", func() {
    Describe("specific scenario", func() {
        It("should verify specific behavior", func() {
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

### Test Troubleshooting

**Tests hang on pod creation:**
```bash
# Check if k3s cluster is running
docker ps | grep k3s

# Increase timeout
go test -tags integration ./test/integration/k8s -v -timeout 30m
```

**CF tests use the mock server:**
```bash
# The suite needs this to reach a real CF
echo $CF_E2E_API_URL
```

**Coverage gaps in tests:**
```bash
# Generate coverage report
make test-unit  # Creates coverage.out

# View coverage
go tool cover -html=coverage.out
```

## Code Review Process

### What Reviewers Look For

- **Correctness**: Does the code work as intended?
- **Testing**: Are there sufficient test cases for new behavior?
- **Performance**: Could this introduce performance regressions?
- **Security**: Are there potential security concerns?
- **Maintainability**: Is the code clear and maintainable?

### Author Response

When addressing feedback:

1. Acknowledge each piece of feedback
2. Make necessary changes or explain why a suggestion isn't adopted
3. Reply to each review comment
4. Request re-review after making changes

## Deployment & Releases

There is no release yet. `.github/workflows/release.yml` publishes to the GitHub Container Registry (GHCR):

- **On every push to main**: The container images, tagged `latest` and `sha-<short commit>`
- **On a version tag** (`v*.*.*`, set by maintainers): After the CI checks pass, the container images and then the Helm chart, both versioned with the tag without the `v`, and a GitHub release with generated notes. The released chart installs the images of the same version

New GHCR packages are private. Before it creates the GitHub release, the workflow pulls the images and the chart without logging in. If that fails, make the `muto-operator`, `muto-mcp` and `charts/muto` packages public in the organisation's package settings, then re-run the failed jobs.

If you change the Go dependencies of the product, run `make licenses` to rewrite `THIRD_PARTY_LICENSES`, and update `NOTICE` if a module was added or removed. `go test ./test/docs` tells you what is out of date.

## Reporting Issues

When reporting bugs, please include:

- Go version (`go version`)
- Kubernetes/Cloud Foundry version (if applicable)
- Steps to reproduce
- Expected vs. actual behavior
- Relevant logs or error messages

## Questions?

- Check existing [issues](https://github.com/muto-io/muto/issues)
- Open a new issue for questions or ideas
- Reach out to the maintainers team for urgent concerns

Thank you for contributing to Muto!
