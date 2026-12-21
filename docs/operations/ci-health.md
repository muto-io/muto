# CI/CD Health

Health of the Muto CI/CD pipeline over the last 30 days, refreshed daily by the docs build. Only the `CI`, `E2E Tests`, `Release` and `Build and Deploy GitHub Pages` workflows are counted, and only runs on `main`, scheduled runs and release tags; pull-request runs are excluded.

<div id="ci-health-root" data-src="data.json">Loading…</div>

## What is measured

| Metric | Definition |
|---|---|
| Workflow success rate | Successful / (successful + failed + timed out) runs per workflow; cancelled and skipped runs are ignored |
| Test pass rate | Same calculation per test job (unit, Kubernetes integration, Kubernetes E2E); this is job-level, not individual spec results. The Cloud Foundry jobs are not tracked because their test steps are non-blocking and the jobs always succeed |
| Dependabot PRs | Pull requests opened in the window, and which of those were merged, per ISO week, plus median time to merge. PRs opened before the window are not counted, even if merged inside it |
| Time to first review | From PR open to the first submitted review by a human other than the author (bot reviews and bot-authored PRs excluded) |
| Time to merge | From PR open to merge (bot-authored PRs excluded); median and p90, shown in the Review turnaround table |

Failures on `main`, scheduled and release runs are also posted to Slack; see [Monitoring and Observability](monitoring-observability.md#cicd-health).
