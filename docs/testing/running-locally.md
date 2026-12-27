# Running Tests Locally

Guide to setting up your development environment and running tests on your machine.

## Prerequisites

### System Requirements

- **OS:** Linux, macOS, or Windows with WSL2
- **RAM:** 8GB minimum (16GB recommended for integration tests)
- **Disk:** 20GB free space
- **CPU:** 4 cores (8+ recommended)

### Required Tools

Install these tools before running tests:

```bash
# Go (1.27+)
go version

# Docker
docker --version

# Kind (Kubernetes in Docker)
kind version

# kubectl
kubectl version --client

# Make
make --version

# Git
git --version
```

### Installation

**macOS:**
```bash
brew install go kind kubernetes-cli
brew install --cask docker  # Docker Desktop
```

**Linux (Ubuntu/Debian):**
```bash
# Go
curl -LO https://go.dev/dl/go1.27.0.linux-amd64.tar.gz
sudo tar -C /usr/local -xzf go1.27.0.linux-amd64.tar.gz
export PATH=$PATH:/usr/local/go/bin

# Docker
curl -fsSL https://get.docker.com | sh
sudo usermod -aG docker $USER

# Kind
curl -Lo ./kind https://kind.sigs.k8s.io/dl/v0.20.0/kind-linux-amd64
chmod +x ./kind
sudo mv ./kind /usr/local/bin/kind

# kubectl
curl -LO https://dl.k8s.io/release/stable.txt
VERSION=$(cat stable.txt)
curl -L "https://dl.k8s.io/release/${VERSION}/bin/linux/amd64/kubectl" -o kubectl
chmod +x ./kubectl
sudo mv ./kubectl /usr/local/bin/kubectl
```

**Windows (WSL2):**
Use Ubuntu/Debian steps above

## Development Environment Setup

### Clone Repository

```bash
git clone https://github.com/muto-io/muto.git
cd muto
```

### Install Dependencies

```bash
# Download Go modules
go mod download
```

The Ginkgo runner and `controller-gen` are started with `go run`, so the tests need nothing else. For the checks [before a pull request](#before-opening-pr) you also need `golangci-lint`, `helm` and Python 3.

### Create Kind Cluster (optional)

The Kubernetes integration suite starts its own k3s cluster in Docker. To run it against kind instead:

```bash
make kind-up
export MUTO_USE_EXISTING_CLUSTER=true

# Verify cluster
kubectl cluster-info --context kind-muto-dev
kubectl get nodes
```

## Running Tests

### Quick Test Suite (5 min)

Test just the core logic without platform integration:

```bash
make test-unit
```

**What it tests:**
- Core packages: scheduler, state machine, tenant validation, messaging
- Platform adapters and reconcilers
- MCP server and tools
- Helm chart and documentation checks

### Full Test Suite

Unit tests + integration tests:

```bash
make test-unit
make test-integration
```

**What it includes:**
1. Unit tests
2. Integration tests - Kubernetes (needs Docker, or an existing cluster)
3. Integration tests - CloudFoundry (mock CF server unless `CF_E2E_API_URL` is set)

If the Kubernetes suite cannot reach or start a cluster, it **fails**. Set `MUTO_SKIP_WITHOUT_CLUSTER=true` to skip it instead.

### Platform-Specific Tests

**Kubernetes only:**
```bash
make test-integration-k8s
```

**CloudFoundry only:**
```bash
make test-integration-cf
```

### Specific Test

Run a single test:

```bash
# By function name
go test ./core/tenant -run TestValidateTenant -v

# By pattern
go test ./... -run "Schedule" -v

# Integration specs, by Ginkgo description
go test -tags integration ./test/integration/k8s -v -ginkgo.focus="Tenant"
```

## Debugging Tests

### Verbose Output

See detailed test logs:

```bash
go test ./core/agent -v
```

### Show Ginkgo Output

For integration tests:

```bash
go test -tags integration ./test/integration/k8s -v -ginkgo.v
```

### Debug Single Test

Stop on first failure:

```bash
# Unit tests
go test ./core/scheduler -run TestCancelJob -v -failfast

# Integration specs
go test -tags integration ./test/integration/k8s -v -ginkgo.focus="Tenant" -ginkgo.fail-fast
```

The `-ginkgo.*` flags only work on the integration suites; unit test packages reject them.

### Print Logs During Test

```go
It("does something", func() {
    By("when this happens")
    GinkgoWriter.Println("Debug output here")
})
```

Run with output:
```bash
go test -tags integration ./test/integration/k8s -v -ginkgo.v
```

### Attach Debugger

Use your IDE's debugger or Delve:

```bash
# Install Delve
go install github.com/go-delve/delve/cmd/dlv@latest

# Run test under debugger
dlv test ./core/tenant -- -test.run TestValidateTenant
```

## Troubleshooting Common Issues

### Docker Not Running

```bash
# macOS
open -a Docker

# Linux (systemd)
sudo systemctl start docker

# Verify
docker ps
```

### No Kubernetes Cluster

The K8s integration suite fails when it cannot reach a cluster. To skip it instead, for example on a machine without Docker:

```bash
MUTO_SKIP_WITHOUT_CLUSTER=true make test-integration-k8s
```

Only the value `true` skips. Once the cluster's API server has answered, even with an error such as rejected credentials, the suite fails.

### Kind Cluster Issues

```bash
# Recreate cluster
make kind-down
make kind-up

# Verify cluster is ready
kubectl cluster-info
kubectl get nodes
```

### Out of Memory

Increase Docker memory limit:

**Docker Desktop (GUI):**
1. Preferences -> Resources
2. Set Memory to 8GB+

### Tests Timeout

Increase timeout for slow systems:

```bash
go test -tags integration ./test/integration/... -timeout 40m
```

### Dependency Download Failures

```bash
# Clear cache
go clean -modcache

# Re-download
go mod download
```

### Tests Pass Locally but Fail in CI

1. **Check Go version:**
   ```bash
   go version  # Should be 1.27+
   ```

2. **Check Docker:**
   ```bash
   docker ps
   ```

3. **Clear cache and retry:**
   ```bash
   go clean -modcache
   go mod tidy
   make test-unit
   ```

## Testing Workflow

### Before Committing

```bash
# Run quick tests
make test-unit

# Check formatting
gofmt -l .

# Run linter
golangci-lint run ./...
```

### Before Pushing

```bash
# Full test suite
make test-unit
make test-integration

# Check coverage
go tool cover -func=coverage.out
```

### Before Opening PR

```bash
# Everything CI checks
golangci-lint run ./...
make build
make test-unit
make test-integration-k8s
make test-integration-cf
helm lint deploy/helm/muto
python3 -m unittest discover -s scripts/ci-health
```

## Viewing Test Coverage

### Generate Coverage Report

```bash
# All tests
go test ./... -coverprofile=coverage.out

# Specific package
go test ./core/agent -coverprofile=coverage.out
```

### View Results

**HTML Report:**
```bash
go tool cover -html=coverage.out
```

**Command Line:**
```bash
go tool cover -func=coverage.out
```

**By threshold:**
```bash
# Find functions below 80% coverage
go tool cover -func=coverage.out | awk '$NF+0 < 80'
```

## Continuous Development

### Test-Driven Development (TDD)

1. Write a failing test, for example `TestMyBehaviour` in `core/scheduler/scheduler_test.go`
2. See it fail: `go test ./core/scheduler -run TestMyBehaviour -v`
3. Write the minimal code to pass
4. Run the test again, then refactor

### Incremental Testing

Test only the packages you changed:

```bash
# Show what files changed
git diff --name-only

# Test a changed package and everything below it
go test ./core/...
```

## Performance Tips

### Find the Slowest Tests

Profile the integration suites to see which specs take the most time and CPU:

```bash
make test-profile                                              # both suites, top 5
scripts/test-profile.sh --suite k8s --top 10                   # K8s only, top 10
scripts/test-profile.sh --report test-results/k8s/report.json  # analyze an existing report
```

The report is written to `test-results/profile/profile.md`. See [Test Profiling](./test-profiling.md) for the current baseline and optimization targets.

### Speed Up Tests

1. **Run in parallel:**
   ```bash
   go test -parallel 8 ./...
   ```

2. **Skip the integration suites during development:** they are behind the `integration` build tag, so `make test-unit` leaves them out.

3. **Use `-run` to select tests:**
   ```bash
   go test ./core/... -run "^TestSchedule"
   ```

4. **Bypass the test cache:**
   ```bash
   go test -count=1 ./...  # Force rerun (don't cache)
   ```

### Improve Resource Usage

```bash
# Limit concurrent tests
go test -p 1 ./...

# Verbosity is off unless you pass -v
go test ./...
```

## IDE Integration

### Visual Studio Code

Install Go extension:
1. Open Extensions (Cmd/Ctrl + Shift + X)
2. Search "Go" -> Install official extension
3. Cmd/Ctrl + Shift + P -> "Go: Install/Update Tools"

**Run tests in VSCode:**
- Right-click test file -> "Run Tests"
- Click CodeLens on test function
- Cmd/Ctrl + Shift + P -> "Go: Toggle Test File" to switch between a file and its test

### GoLand / IntelliJ IDEA

Built-in Go support:
1. Open test file
2. Click green play icon next to test name
3. Or right-click -> "Run"

### Vim/Neovim

```vim
" Install vim-go plugin
" Then use: :GoTest
```

## GitHub Actions Locally

### Simulate CI Environment

Use `act` to run GitHub Actions locally:

```bash
# Install act
brew install act

# Run one job from .github/workflows/ci.yml
act -j unit-test
```

## Making Changes

### Typical Workflow

```bash
# 1. Create branch
git checkout -b feature/my-feature

# 2. Make changes
vim core/scheduler/scheduler.go
vim core/scheduler/scheduler_test.go

# 3. Run tests
make test-unit

# 4. If tests pass, run the integration suites
make test-integration

# 5. Format code
gofmt -w .

# 6. Commit
git add -A
git commit -m "feat: add my feature"

# 7. Push and create PR
git push -u origin feature/my-feature
```

### Common Make Targets

```bash
make build                 # Build bin/muto-operator and bin/muto-mcp
make generate              # Regenerate CRDs and deepcopy code
make test-unit             # Unit tests with coverage
make test-integration      # Both integration suites with go test
make test-integration-k8s  # Kubernetes suite with Ginkgo
make test-integration-cf   # CloudFoundry suite with Ginkgo
make test-e2e              # test-integration-k8s and test-integration-cf
make test-profile          # Profile the integration suites
make kind-up               # Create the muto-dev kind cluster
make kind-down             # Delete it
make docker-build          # Build the images
make docker-push           # Build and push the images
```

---

## Related Documentation

- [:octicons-book-24: **Testing Overview**](./overview.md) - Testing strategy
- [:octicons-book-24: **Unit Tests**](./unit-tests.md) - Unit testing guide
- [:octicons-book-24: **Integration Tests**](./integration-tests.md) - Integration testing guide
- [:octicons-book-24: **Development Setup**](../development/setup.md) - Full development setup
- [:octicons-book-24: **Contributing Guide**](../development/contributing.md) - Contribution workflow

---
