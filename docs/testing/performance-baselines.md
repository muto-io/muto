# Performance Baselines

`test/integration/k8s/performance_test.go` times how long jobs take from submission until they are `Running` and all their Pods run. The specs are part of `make test-integration-k8s`.

## Baselines

Measured on 2026-12-27 on an 8 CPU Linux machine with k3s in Docker, three runs:

| Spec | Measured | Limit |
|------|----------|-------|
| One job, one agent | 4.3 s to 8.2 s | 45 s |
| One job, five agents | 3.5 s to 4.5 s | 30 s |
| Three jobs, one agent each | 2.5 s to 3.4 s | 30 s |

The limits are about five times the slowest run, and never below 30 seconds. A spec fails only on a large slowdown, such as a reconciler that waits or retries where it didn't before.

The numbers include Pod scheduling and container start, not only the operator. The image tag is `latest`, so Kubernetes contacts the registry for every Pod, and a slow registry shows up in the timings.

## Reading a Run

Each spec adds a `duration` entry to `test-results/k8s/report.json`:

```bash
jq -r '.[].SpecReports[] | select(.ReportEntries != null)
  | .LeafNodeText + ": " + (.ReportEntries[] | select(.Name == "duration") | .Value.Representation)' \
  test-results/k8s/report.json
```

CI uploads the report as the `k8s-test-results` artifact.

## Load

The stress specs in `test/integration/k8s` (`stress_testing_test.go`, `k8s_stress_comprehensive_test.go`) and `test/integration/cf/e2e_stress_test.go` cover many jobs, replicas and quick create and delete cycles. Their Pod counts are kept small so shared runners stay stable.

## Not Covered

There is no trend tracking or fine-grained regression detection. Shared CI runners vary too much for small differences to mean anything.
