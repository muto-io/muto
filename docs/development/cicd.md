# CI/CD Pipeline

Muto uses GitHub Actions for continuous integration and deployment. This document describes the automated workflows and how to work with them.

## Overview

The workflows automate:
- **Testing** - Unit tests, integration tests, E2E tests
- **Building** - Compile the binaries; build and push container images
- **Quality** - Lint with golangci-lint, lint the Helm chart
- **Publishing** - Container images, the Helm chart and this documentation

No workflow deploys Muto to a staging or production cluster.

## Workflows

### Main CI Workflow (`.github/workflows/ci.yml`)

**Triggers:**
- Push to any branch
- Pull request targeting `main`

**Jobs** (run independently):

| Job | What it does |
|-----|--------------|
| Lint | `golangci-lint` |
| Unit Tests | `make test-unit`, uploads `coverage.out` |
| Build | `make build` |
| Integration Tests (K8s) | `make test-integration-k8s` (k3s via testcontainers) |
| Integration Tests (Cloud Foundry) | `make test-integration-cf` (mock CF server) |
| Helm Lint | `helm lint deploy/helm/muto` |
| CI Health Script Tests | `python -m unittest discover -s scripts/ci-health` |

### E2E Tests Workflow (`.github/workflows/e2e-tests.yml`)

Runs the integration suites against a kind cluster and a real Cloud Foundry.

**Triggers:**
- Pull request or push to `main` that changes `platform/**`, `core/**`, `test/integration/**`, the workflow, `Makefile`, `go.mod` or `go.sum`
- Weekly schedule (Monday 2 AM UTC)

**Jobs:**

**Kubernetes E2E Tests:**
- Creates a kind cluster
- Runs `make test-integration-k8s` against it (the suite runs the reconcilers in-process; no operator is deployed)
- Timeout: 15 minutes

**CloudFoundry E2E Tests:**
- Deploys [CF on kind](https://github.com/cloudfoundry/k8s-deployment) in the job
- Runs the CF integration tests against it
- Timeout: 45 minutes

Both upload `test-results/<suite>/`. A final **E2E Tests Status** job fails unless both passed.

### Release Workflow (`.github/workflows/release.yml`)

- Push to `main` or a `v*.*.*` tag: builds and pushes the `muto-operator` and `muto-mcp` images to `ghcr.io/muto-io`
- `v*.*.*` tag only, each step waiting for the one before:
    1. Runs the [CI workflow](https://github.com/muto-io/muto/blob/main/.github/workflows/ci.yml); the images are not built if it fails
    2. Pushes the images, then the Helm chart to `oci://ghcr.io/muto-io/charts`, with the tag (without `v`) as chart version and app version
    3. Pulls images and chart without logging in, which fails while the packages are private
    4. Creates the GitHub release with generated notes

The images and the chart are signed keyless with [cosign](https://github.com/sigstore/cosign), and the images carry an SBOM. Verify a release with cosign 3:

```bash
cosign verify ghcr.io/muto-io/muto-operator:<version> \
  --certificate-identity-regexp '^https://github.com/muto-io/muto/\.github/workflows/release\.yml@' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
docker buildx imagetools inspect ghcr.io/muto-io/muto-operator:<version> --format '{{ json .SBOM }}'
```

Actions are pinned to commits and base images to digests. Dependabot updates both. The `kind` and Helm versions in the workflows are updated by hand.

### Documentation Build Workflow (`.github/workflows/pages.yml`)

Builds and deploys documentation to GitHub Pages.

**Triggers:**
- Push to main branch (if `docs/`, `scripts/ci-health/`, `README.md`, `CONTRIBUTING.md` or the workflow changed)
- Pull requests touching `docs/`, `scripts/ci-health/` or the workflow (build only, no deploy; metrics are not collected)
- Daily schedule (06:00 UTC) to refresh the CI/CD health dashboard
- Manual trigger

**Steps:**

1. **Checkout** - Clone repository
2. **Setup Python** - Install Python 3.14
3. **Install dependencies** - `pip install -r docs-requirements.txt`
4. **Collect CI/CD health metrics** - `scripts/ci-health/collect.py` writes `data.json` for the dashboard (non-blocking: a failure leaves the dashboard in its "unavailable" state)
5. **Build docs** - `mkdocs build`
6. **Add .nojekyll** - Disable Jekyll processing
7. **Upload artifact** - Save built site
8. **Deploy to Pages** - GitHub Pages deployment (main branch only, never for pull requests)

**Output:** Deployed to `muto-io.github.io/muto`

### Security Workflow (`.github/workflows/security.yml`)

Runs on pull requests and pushes to `main`, and every Monday.

| Job | Checks | Fails when |
|-----|--------|------------|
| CodeQL | Go, Python and workflow code | The job only analyzes. GitHub's code scanning check reports new alerts on the pull request. |
| Go vulnerabilities | `govulncheck` on dependencies and the standard library | The code calls anything with a known vulnerability (`govulncheck` has no severity levels). |
| Image scan | Trivy on the operator and MCP images | There is a high or critical finding that has a fix. |

CodeQL and Trivy results show up in the Security tab, and `govulncheck` writes to the job log. Snyk is not used.

A standard library finding is usually fixed by raising the `go` version in `go.mod`.

### CI Failure Notify Workflow (`.github/workflows/ci-failure-notify.yaml`)

Posts failures and recoveries of `CI`, `E2E Tests`, `Security`, `Release` and the Pages build to Slack.

**Triggers:**
- `workflow_run` completion of the workflows above (pull-request runs are skipped)
- Manual trigger, which sends a test message to verify the webhook

Requires the `SLACK_WEBHOOK_URL` repository secret; without it the job logs a notice and exits. A failure that a newer passing run has already superseded is not reported. The logic lives in `scripts/ci-health/notify.py` and is covered by the `ci-health-test` job in `ci.yml` (`python -m unittest discover -s scripts/ci-health`). See [CI/CD Health](../operations/ci-health.md) for the dashboard.

### Dependabot Workflow (`.github/workflows/dependabot-auto-merge.yaml`)

For pull requests opened by Dependabot:
- Patch and minor updates get auto-merge (squash) enabled; they merge once a maintainer has approved them and the other branch requirements are met
- Major updates are left for manual review, and so are grouped updates, whose title names no versions

### SLA Monitor Workflow (`.github/workflows/sla-monitor.yaml`)

Reports the review age of pull requests as a check, and daily labels and comments on those waiting too long.

## Running Tests Locally

Before pushing, run tests locally to catch issues early.

### Unit Tests

```bash
# Run the unit tests as CI does
make test-unit

# Run specific package
go test ./core/agent

# Run with coverage
go test ./... -cover

# Run with verbose output
go test ./... -v

# Run specific test
go test ./core/agent -run TestPhaseIsTerminal
```

### Lint

See [:octicons-book-24: **Code Style Guide**](./style.md#linting) for detailed linting guidelines.

```bash
# Run golangci-lint
golangci-lint run ./...

# Auto-fix some issues
golangci-lint run ./... --fix
```

### Format Check

See [:octicons-book-24: **Code Style Guide**](./style.md#formatting) for formatting standards.

```bash
# Check formatting
gofmt -l ./

# Auto-format
gofmt -w ./
```

### Build

```bash
# Build bin/muto-operator and bin/muto-mcp for the current platform
make build

# Cross-compile
GOOS=linux GOARCH=amd64 go build -o muto-operator-linux-amd64 ./cmd/muto-operator
GOOS=darwin GOARCH=amd64 go build -o muto-mcp-darwin-amd64 ./cmd/muto-mcp
```

### Integration Tests

```bash
# Run integration tests
make test-integration-k8s

# Run with specific cluster
export MUTO_USE_EXISTING_CLUSTER=true
export KUBECONFIG=~/.kube/config
make test-integration-k8s
```

### E2E Tests

```bash
# Create kind cluster
make kind-up

# Run E2E tests against it (without this variable the K8s suite starts its own k3s)
MUTO_USE_EXISTING_CLUSTER=true make test-e2e

# Clean up
make kind-down
```

### Documentation Build

```bash
# Install dependencies
pip install -r docs-requirements.txt

# Build documentation
mkdocs build

# Serve locally
mkdocs serve
```

## Merge Requirements

See the [Contributing Guide](./contributing.md) for review and merge requirements. Fix failing checks before asking for review.

## Environment Variables

Workflows use these credentials:

| Secret | Purpose |
|--------|---------|
| `GITHUB_TOKEN` | Provided by GitHub; pushes images and the chart to `ghcr.io`, reads run data |
| `SLACK_WEBHOOK_URL` | Slack notifications (optional) |

## Troubleshooting

### CI Fails Locally But Passes on Push

**Cause:** Different Go version, dependencies, or environment

**Fix:**
```bash
# Match CI environment
go version  # Should match go.mod
go mod tidy
go mod verify
make test-unit
```

### E2E Tests Timeout

**Cause:** Slow cluster or resource contention

**Solution:** raise the `-timeout` flag of `test-integration-k8s` in the `Makefile`, or `CF_TEST_TIMEOUT` for the CF suite:
```bash
make test-integration-cf CF_TEST_TIMEOUT=20m
```

The workflow step and job `timeout-minutes` in `e2e-tests.yml` still apply in CI.

### Documentation Build Fails

**Cause:** Missing dependencies or invalid markdown

**Fix:**
```bash
# Reinstall dependencies
pip install --upgrade -r docs-requirements.txt

# Build and read the warnings (broken links are reported here)
mkdocs build
```

### Dependabot PR Keeps Failing

**Cause:** Dependency incompatibility

**Solution:**
1. Manual merge is acceptable for incompatible updates
2. Update code to use new API
3. Comment on PR to request manual merge

## Best Practices

1. **Run tests locally before pushing**
   - Catch issues early
   - Avoid wasting CI resources

2. **Keep commits atomic**
   - One logical change per commit
   - Makes bisecting easier for debugging

3. **Write meaningful commit messages**
   - First line: summary (50 chars max)
   - Blank line
   - Details and rationale

4. **Update tests with code changes**
   - Add tests for new features
   - Update tests for changed behavior
   - Check coverage of the changed packages

5. **Keep branches short-lived**
   - Merge frequently (daily if possible)
   - Reduces merge conflicts
   - Easier to review

6. **Monitor CI performance**
   - Long CI times slow development
   - Optimize slow tests
   - Consider parallelization

## Viewing Workflow Results

### GitHub Actions UI

1. Go to repository on GitHub
2. Click "Actions" tab
3. Select workflow from left panel
4. Click run to see details
5. Click job to see step logs

### Local Inspection

```bash
# View latest workflow run
gh run list --limit 10

# View specific run details
gh run view <run-id>

# View job logs
gh run view <run-id> --log
```

## Related Documentation

- [:octicons-book-24: **Code Style Guide**](./style.md) - Formatting, linting, and code standards
- [:octicons-book-24: **Testing Strategy**](./testing-strategy.md) - Test organization and best practices
- [:octicons-book-24: **Contributing Guide**](./contributing.md) - Contributing workflow
- [:octicons-book-24: **Development Setup**](./setup.md) - Local development environment
