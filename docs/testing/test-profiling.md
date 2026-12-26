# Test Profiling

How to find the slowest integration tests, and the baseline measured when the profiling script was added.

## Profiling Script

`scripts/test-profile.sh` profiles the Ginkgo integration suites (`--help` lists all options):

```bash
make test-profile                                    # both suites, top 5
scripts/test-profile.sh --suite k8s --top 10         # K8s only, top 10
scripts/test-profile.sh --suite cf --cpuprofile      # CF with a Go CPU profile
scripts/test-profile.sh --focus "A2A Gateway"        # only matching specs
scripts/test-profile.sh --report path/to/report.json # analyze an existing report
```

It runs each suite with a Ginkgo JSON report and lists the slowest nodes, including `BeforeSuite`/`AfterSuite`. It also records CPU time and peak RSS of the test process with GNU time and, for the K8s suite, CPU and memory of the cluster containers with `docker stats`. The report is written to `test-results/profile/profile.md`; the raw data per suite, such as `specs.tsv` with one row per node, is in `test-results/profile/<suite>/`.

**Requirements:** Go and `jq`. GNU time (`gtime` on macOS) and Docker are optional; without them the CPU/RSS and cluster metrics are skipped.

### Analyzing CI Runs

`make test-integration-k8s` and `make test-integration-cf` also write `test-results/<suite>/report.json`. The CI workflows upload that directory as the `k8s-test-results` and `cf-test-results` artifacts, so any run can be analyzed without rerunning it:

```bash
gh run download <run-id> --repo muto-io/muto -n k8s-test-results -D /tmp/k8s-results
scripts/test-profile.sh --report /tmp/k8s-results/report.json --top 10
```

## Baseline

Slowest nodes, mean over 5 E2E runs (GitHub-hosted `ubuntu-latest`). The follow-up issues describe the root causes.

| Node                                                                       | Suite | Mean    |
|----------------------------------------------------------------------------|-------|---------|
| `[BeforeSuite]`                                                            | CF    | 120.4 s |
| CF Failure Scenarios … should handle concurrent task creation failures     | CF    | 13.0 s  |
| A2A Gateway Lifecycle provisions gateway Deployment, Service, and Secret … | K8s   | 8.7 s   |
| A2A Gateway Lifecycle injects MUTO_A2A_GATEWAY and MUTO_A2A_TOKEN …        | K8s   | 7.9 s   |
| Failure Scenarios Namespace Termination …                                  | K8s   | 6.2 s   |
| Stress Testing Scheduler Performance …                                     | K8s   | 6.1 s   |

CPU and memory from a local run of `scripts/test-profile.sh --suite all --cpuprofile` (8 CPUs; K8s on k3s via testcontainers, CF against the mock server):

| Metric                       | K8s                     | CF               |
|------------------------------|-------------------------|------------------|
| Suite run time               | 89 s                    | 71 s             |
| Test process CPU utilization | 3% of one core          | < 1% of one core |
| Test process peak RSS        | 61 MiB                  | 23 MiB           |
| Cluster CPU avg / peak       | 167% / 535% of one core | n/a              |
| Cluster memory peak          | 566 MiB                 | n/a              |

**Both suites are bound by waiting, not CPU.** The test process is almost idle, and the Go CPU profile shows no hotspot worth optimizing. Test time goes into fixed sleeps, polling intervals, sequential create-and-wait loops, and cleanup that blocks on namespace deletion.

## Results for #89–#91

### In CI

Mean spec time over 5 runs of the Kubernetes E2E job on the change's pull request (GitHub-hosted `ubuntu-latest`, `ginkgo` with 4 processes). "Before" is the last 5 successful E2E runs on `main` ahead of it. All four specs meet their targets.

| Spec                               | Target  | Before | After | After, range |
|------------------------------------|---------|--------|-------|--------------|
| A2A Gateway provisions … (#89)     | < 3 s   | 6.5 s  | 1.2 s | 1.0–1.7 s    |
| A2A Gateway injects … (#89)        | < 3 s   | 12.4 s | 1.7 s | 1.5–2.2 s    |
| Namespace Termination (#90)        | < 2 s   | 17.8 s | 1.2 s | 1.2 s        |
| Scheduler Performance (#91)        | < 2.5 s | 2.9 s  | 1.5 s | 0.7–2.4 s    |

Whole-suite time did not change measurably: 41–66 s after, 34–67 s before.

### On a busier local machine

Mean spec time over 5 full K8s suite runs on one local kind cluster (node v1.27.3, `ginkgo -procs=4`), before and after the change. The last column is a single run of the spec on its own.

| Spec                               | Target  | Before | After | After, alone |
|------------------------------------|---------|--------|-------|--------------|
| A2A Gateway provisions … (#89)     | < 3 s   | 7.0 s  | 1.9 s | 1.3 s        |
| A2A Gateway injects … (#89)        | < 3 s   | 13.4 s | 3.3 s | 1.7 s        |
| Namespace Termination (#90)        | < 2 s   | 22.9 s | 2.3 s | 1.2 s        |
| Scheduler Performance (#91)        | < 2.5 s | 2.8 s  | 3.8 s | 0.9 s        |

Within the full suite on this machine, three of the four specs miss their target, so a loaded runner could too. Whole-suite time did not change measurably: it varies between 100 and 180 s from run to run, mostly with the pod eviction specs.

**Do not wait for namespace deletion in a spec.** Kubernetes waits about 5 s after a namespace is deleted before it removes anything in it. Delete the namespace and let `waitForTestNamespaces` check it after the suite, or delete the object under test yourself.

**Scheduler latency depends on what else the operator is doing.** The operator handles AgentJobs one at a time, and all parallel specs share it. A trace of reconciles during full suite runs showed each new job waiting for the ones ahead of it. The spec took up to 6 s in some runs; no slow run was traced, so queueing is the likely explanation, not a proven one.

**The ~2 s outliers reported in #91** came mainly from the test suite's operator running with client-go's default rate limit (5 requests/s, burst 10, per resource type), which #126 removed. Throttled requests held the single AgentJob worker, so new jobs queued behind other specs' jobs. In 5 local runs each on the pre-#126 code, the median time to `Running` was 2.5 s with the limit and 1.0 s without. Queueing alone can still cause delays on a loaded machine.

---

## Verifying an Optimization

1. Note the node's time from the baseline above or from its issue.
2. After the change, analyze the JSON reports of a few CI runs with `scripts/test-profile.sh --report …`.
3. Compare `specs.tsv` before and after. For CI-wide effects, compare the job durations too.

---

## Related Documentation

- [:octicons-book-24: **Running Tests Locally**](./running-locally.md) - Performance tips and local setup
- [:octicons-book-24: **E2E Tests**](./e2e-tests.md) - E2E test infrastructure
- [:octicons-book-24: **Integration Tests**](./integration-tests.md) - Integration testing guide

---
