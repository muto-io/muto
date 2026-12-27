# Installation Guide

Choose your path based on your role:

- **[👥 Users & Operators](#for-users-operators)** - Deploy Muto using Docker and Helm (recommended)
- **[👨‍💻 Developers](#for-developers-contributors)** - Build from source and contribute to Muto

---

## For Users & Operators

### Quick Start: Deploy with Docker & Helm

Muto is distributed as pre-built Docker images. No Go compilation needed.

**Prerequisites:**
- A Kubernetes cluster and kubectl
- Helm 3.10+

**Installation paths:**

1. **Kubernetes (Recommended)** -> [Kubernetes Deployment Guide](../deployment/kubernetes/install.md)
   - Use Helm charts for production deployments
   - Supports multiple tenants and several operator replicas with leader election
   - Most common production path

2. **CloudFoundry** -> [CloudFoundry Deployment Guide](../deployment/cf.md)
   - Deploy to CloudFoundry environments
   - Alternative to Kubernetes

3. **Local Testing** -> [Quick Start](./quick-start.md)
   - 5-minute walkthrough on a local kind cluster

### System Requirements

**For Kubernetes deployment:**
- Kubernetes 1.24+
- Helm 3.10+

**For local testing:**
- Docker or Docker Desktop
- kind and kubectl
- 4GB RAM minimum

---

## For Developers & Contributors

### Build from Source

To contribute to Muto or customize the build, you'll need to compile from source.

#### Prerequisites

1. **Go 1.27+**

   **macOS:**
   ```bash
   brew install go
   ```

   **Linux:**
   ```bash
   curl -LO https://dl.google.com/go/go1.27.0.linux-amd64.tar.gz
   sudo tar -C /usr/local -xzf go1.27.0.linux-amd64.tar.gz
   export PATH=$PATH:/usr/local/go/bin
   ```

   **Windows:**
   Download from [golang.org](https://golang.org/dl/)

   **Verify:**
   ```bash
   go version
   ```

2. **Docker** (for building images)

   **macOS/Windows:** [Docker Desktop](https://www.docker.com/products/docker-desktop)

   **Linux:**
   ```bash
   curl -fsSL https://get.docker.com -o get-docker.sh
   sudo sh get-docker.sh
   sudo usermod -aG docker $USER
   ```

3. **Git, Make, and other tools**

   **macOS:**
   ```bash
   brew install make git
   ```

   **Linux:**
   ```bash
   sudo apt-get install build-essential git  # Debian/Ubuntu
   ```

#### Clone and Build

```bash
git clone https://github.com/muto-io/muto.git
cd muto
```

**Build:**
```bash
make build
# Outputs: bin/muto-operator, bin/muto-mcp
```

Neither binary has command-line flags such as `--version`; both are configured through [environment variables](../configuration/environment-variables.md). To check the build:
```bash
ls -l bin/
```

#### Build Docker Images

For local Kubernetes testing:

```bash
make docker-build
# Tags ghcr.io/muto-io/muto-operator:<version> and ghcr.io/muto-io/muto-mcp:<version>,
# where <version> is the output of: git describe --tags --always --dirty
```

Push to your own registry (`REGISTRY` replaces `ghcr.io/muto-io`):
```bash
make docker-push REGISTRY=myregistry.com/muto
```

#### Run Tests

```bash
# Unit tests
make test-unit

# Integration tests (the Kubernetes suite requires Docker)
make test-integration
```

#### Local Development with kind

Create a local Kubernetes cluster:

```bash
brew install kind  # or use the official installer

# Create the muto-dev cluster and apply the CRDs
make kind-up

# Build and load the operator image
make docker-build
kind load docker-image ghcr.io/muto-io/muto-operator:$(git describe --tags --always --dirty) --name muto-dev
```

To deploy that image, see [Deploy Muto to the Cluster](../development/setup.md#deploy-muto-to-the-cluster).

---

## Next Steps

**Users:** Follow the [Kubernetes Deployment Guide](../deployment/kubernetes/install.md) or [CloudFoundry guide](../deployment/cf.md)

**Developers:** Check out [Development Setup](../development/setup.md) and [Contributing Guidelines](../development/contributing.md)

**Everyone:** Try the [Quick Start](./quick-start.md)

---

## Troubleshooting

### Docker daemon not running
```bash
docker ps
# If it fails, start Docker Desktop or:
sudo systemctl start docker
```

### Kubernetes connection issues
```bash
kubectl cluster-info
kubectl get nodes
```

### Go version mismatch (developers only)
```bash
go version
# Update from golang.org if needed
```

### kind cluster issues (developers only)
```bash
# Ensure Docker has 8GB+ RAM
make kind-down
make kind-up
```

---

**Support:** [GitHub Issues](https://github.com/muto-io/muto/issues)
