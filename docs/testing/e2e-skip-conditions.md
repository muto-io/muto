# E2E Test Skip Conditions

When the integration and E2E suites skip specs, and how to tell that they ran.

## What Each Suite Needs

| Suite | Needs | Without it |
|-------|-------|------------|
| Kubernetes | Docker (for k3s), or a kubeconfig with `MUTO_USE_EXISTING_CLUSTER=true` | Fails |
| CloudFoundry | Nothing. `CF_E2E_API_URL`, `CF_E2E_USERNAME` and `CF_E2E_PASSWORD` for a real one | Uses an in-process mock server |

For setup, see [Running Tests Locally](./running-locally.md).

## Skip Conditions

| Suite | Message | When | Fix |
|-------|---------|------|-----|
| Kubernetes | `Kubernetes cluster not available: ...` | `MUTO_SKIP_WITHOUT_CLUSTER=true` and no API server answered. Skips the whole suite. | Start Docker, or point `KUBECONFIG` at a cluster |
| CloudFoundry | `needs a real Cloud Foundry` | The suite runs against the mock server. Skips the specs the mock cannot answer. | Set `CF_E2E_API_URL` |

A failed setup after the API server has answered always fails the suite. A real Cloud Foundry that is configured but unreachable fails it too.

## Checking That Specs Ran

A run can succeed with specs skipped. `make verify-specs` reads the report of the last run, prints how many specs ran, were skipped and failed, and fails if nothing ran or a spec was skipped:

```bash
make test-integration-k8s
make verify-specs SUITE=k8s

# Against the mock server, one skip message is expected
make test-integration-cf
make verify-specs SUITE=cf ALLOW_SKIP="needs a real Cloud Foundry"
```

It works with `make test-integration-k8s` and `make test-integration-cf`, which write `test-results/<suite>/report.json`. `make test-integration` writes no report.

## In CI

| Workflow | Job | Expected skips |
|----------|-----|----------------|
| `CI` | Integration Tests (K8s) | None |
| `CI` | Integration Tests (Cloud Foundry), mock server | `needs a real Cloud Foundry` |
| `E2E Tests` | Kubernetes E2E Tests | None |
| `E2E Tests` | CloudFoundry E2E Tests, real CF on kind | None |

Each job has a `Verify ... specs ran` step whose log shows the counts, for example `test-results/k8s/report.json: 50 run, 0 skipped, 0 failed`.

## Troubleshooting

- **`no specs ran`**: the suite was skipped, or a focus or label filter matched nothing. The test output names the reason.
- **`report.json: no such file or directory`**: the suite did not finish. Look at the test output first.
- **Debugging a spec**: see [Debugging Tests](./running-locally.md#debugging-tests).
