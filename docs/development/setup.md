# Development Environment Setup

This guide helps you set up a local development environment to contribute to Muto.

## Prerequisites

### System Requirements

- **OS**: Linux, macOS, or Windows with WSL2
- **CPU**: 2+ cores (4+ recommended)
- **RAM**: 4GB minimum (8GB+ recommended)
- **Disk**: 20GB free space (for Docker images and build artifacts)

### Required Tools

#### Go 1.27+

The project uses Go 1.27 or later (see `go.mod`). Install from [golang.org](https://golang.org/dl/).

**Verify installation:**
```bash
go version
# Expected: go version go1.27.0 (or later)
```

#### Docker

Required for building container images and running integration tests.

**macOS/Windows:** Install [Docker Desktop](https://www.docker.com/products/docker-desktop)

**Linux:**
```bash
curl -fsSL https://get.docker.com -o get-docker.sh
sudo sh get-docker.sh
sudo usermod -aG docker $USER
newgrp docker
```

**Verify installation:**
```bash
docker run hello-world
```

#### kubectl

Kubernetes CLI for managing test clusters.

**macOS:**
```bash
brew install kubectl
```

**Linux:**
```bash
curl -LO "https://dl.k8s.io/release/$(curl -L -s https://dl.k8s.io/release/stable.txt)/bin/linux/amd64/kubectl"
sudo install -o root -g root -m 0755 kubectl /usr/local/bin/kubectl
```

**Windows (WSL2):** use the Linux steps inside WSL2.

**Verify installation:**
```bash
kubectl version --client
```

#### kind

Kubernetes in Docker-creates local K8s clusters for testing.

```bash
go install sigs.k8s.io/kind@latest
```

**Verify installation:**
```bash
kind version
```

#### make

Build automation tool.

**macOS:**
```bash
brew install make
```

**Linux (Debian/Ubuntu):**
```bash
sudo apt-get install make
```

**Windows:** Install via [GNU Make for Windows](https://gnuwin32.sourceforge.net/packages/make.htm) or WSL2

**Verify installation:**
```bash
make --version
```

#### Optional: Code Editor/IDE

- **VS Code** with [Go extension](https://marketplace.visualstudio.com/items?itemName=golang.Go)
- **GoLand** (JetBrains)
- **vim/neovim** with gopls

## Clone the Repository

```bash
git clone https://github.com/muto-io/muto.git
cd muto
```

## Build from Source

### Install Dependencies

```bash
go mod download
go mod tidy
```

### Generate Code

Generate Kubernetes CRDs and code from type definitions:

```bash
make generate
```

This runs `controller-gen` to create:
- CRD manifests in `deploy/crds/`
- Go deepcopy methods in `platform/k8s/types/`

### Build Binaries

Development build (includes debug symbols):

```bash
make build
```

Creates:
- `bin/muto-operator` - Kubernetes operator
- `bin/muto-mcp` - MCP server

Neither binary has command-line flags such as `--version`; both are configured through [environment variables](../configuration/environment-variables.md). `muto-operator` and `muto-mcp` start right away and need a kubeconfig. To check the build:
```bash
ls -l bin/
```

### Build Docker Images

For local testing:

```bash
make docker-build
```

This builds:
- `ghcr.io/muto-io/muto-operator:<version>`
- `ghcr.io/muto-io/muto-mcp:<version>`

`<version>` is the output of `git describe --tags --always --dirty`; override it with `VERSION=...`.

To push to your own registry (`REGISTRY` replaces `ghcr.io/muto-io`):

```bash
make docker-push REGISTRY=myregistry.com/muto
```

## Local Kubernetes Cluster

### Create a Test Cluster

```bash
make kind-up
```

This creates a kind cluster named `muto-dev` (one control-plane node, two workers) with:
- the default Kubernetes version of your kind release
- the CRDs from `deploy/crds/` applied
- the current kubectl context set to `kind-muto-dev`

**Verify cluster:**
```bash
kubectl cluster-info
kubectl get nodes
```

### Deploy Muto to the Cluster

Option 1: Use the Helm chart with your local image (needs [Helm](https://helm.sh/docs/intro/install/)):
```bash
make docker-build
VERSION=$(git describe --tags --always --dirty)
kind load docker-image ghcr.io/muto-io/muto-operator:$VERSION --name muto-dev
helm install muto-operator ./deploy/helm/muto \
  --namespace muto-system --create-namespace \
  --set image.tag=$VERSION \
  --set installCRDs=false
```

`installCRDs=false` is needed because `make kind-up` already applied the CRDs; Helm refuses to take over objects it did not create.

Option 2: Run the operator locally (`make build` first; the CRDs are already applied):
```bash
./bin/muto-operator
```

**Verify operator is running:**
```bash
kubectl get pods -n muto-system
# Or if running locally, check logs in terminal
```

### Clean Up Cluster

```bash
make kind-down
```

## Running Tests

### Unit Tests

Fast, in-memory tests with no dependencies:

```bash
make test-unit
```

Generates coverage report in `coverage.out`:
```bash
go tool cover -html=coverage.out
```

### Integration Tests

The Kubernetes suite starts a k3s cluster in Docker; the CloudFoundry suite runs against an in-process mock server. See [Integration Tests](../testing/integration-tests.md).

**All integration tests:**
```bash
make test-integration
```

**Kubernetes integration tests only:**
```bash
make test-integration-k8s
```

**CloudFoundry integration tests only:**
```bash
make test-integration-cf
```

**Run specific test:**
```bash
go test -tags integration ./test/integration/k8s -v -ginkgo.focus="AgentJob"
```

### End-to-End Tests

The integration suites are the end-to-end tests. This runs both with the Ginkgo runner:

```bash
make test-e2e
```

### Test with Coverage

```bash
go test ./... -coverprofile=coverage.out
go tool cover -html=coverage.out -o coverage.html
open coverage.html
```

## IDE Setup

### VS Code

**Install Go extension:**
1. Open Extensions (Ctrl+Shift+X)
2. Search for "Go"
3. Install the official Go extension by Google

**Configure settings.json:**
```json
{
  "go.lintOnSave": "package",
  "go.lintTool": "golangci-lint-v2",
  "go.formatTool": "goimports",
  "go.useLanguageServer": true,
  "[go]": {
    "editor.formatOnSave": true,
    "editor.codeActionsOnSave": {
      "source.organizeImports": true
    }
  }
}
```

### GoLand

1. Open project settings (Cmd+, on macOS or Ctrl+Alt+S on Linux/Windows)
2. Go -> Code Style -> Go
3. Set formatting to "goimports"
4. Enable inspections for common issues

### vim/neovim with gopls

Use [coc.nvim](https://github.com/neoclide/coc.nvim) or [vim-lsp](https://github.com/prabirshrestha/vim-lsp) with gopls configured.

## Development Workflow

### 1. Create a feature branch

```bash
git checkout -b feature/your-feature-name
```

### 2. Make changes

Edit code, write tests, commit regularly.

### 3. Run tests locally

```bash
make test-unit
# Test specific package:
go test ./core/agent -v
```

### 4. Format and lint

```bash
go fmt ./...
go vet ./...
```

Or use `golangci-lint` (if installed):
```bash
golangci-lint run ./...
```

### 5. Commit with proper message format

```bash
git commit -m "feat: add new scheduler optimization

- Improved job assignment algorithm
- Added unit tests for edge cases
- Updated documentation"
```

See [Contributing](./contributing.md) for commit message guidelines.

### 6. Push and open PR

```bash
git push origin feature/your-feature-name
```

Then open a pull request on GitHub.

## Troubleshooting

### Module tidy fails

```bash
# Clear module cache
go clean -modcache
# Re-download dependencies
go mod tidy
```

### kind cluster creation fails

```bash
# Check Docker is running and has resources
docker ps
docker system df

# Delete problematic cluster
make kind-down

# Try again
make kind-up
```

### Tests timeout

Increase test timeout:
```bash
go test -tags integration ./test/integration/... -timeout 30m -v
```

### Docker image build fails

Check available disk space:
```bash
df -h
docker system prune  # Clean up dangling images
```

### golangci-lint not found

Install it:
```bash
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
```

## Related Documentation

- [:octicons-book-24: **Code Style Guide**](./style.md) - Code standards and conventions
- [:octicons-book-24: **Contributing Guide**](./contributing.md) - Code contribution process
- [:octicons-book-24: **Testing Strategy**](./testing-strategy.md) - Testing best practices
- [:octicons-book-24: **Debugging Guide**](./debugging.md) - Troubleshooting techniques
- [:octicons-book-24: **CI/CD Pipeline**](./cicd.md) - Automated testing and deployment

---
