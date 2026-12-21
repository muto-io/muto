"""Collect CI/CD health metrics from the GitHub API into data.json.

Run from the Pages build (see .github/workflows/pages.yml). Environment:
GITHUB_TOKEN, GITHUB_REPOSITORY. A failing metric becomes null with an entry
under "errors"; the script still exits 0 so the docs build is never blocked.
"""

from __future__ import annotations

import argparse
import json
import os
import sys
from datetime import datetime, timedelta, timezone
from pathlib import Path

import metrics
from ghapi import GitHubClient, GitHubError

WINDOW_DAYS = 30
DEFAULT_OUTPUT = "docs/operations/ci-health/data.json"


RUNS_CHUNK_DAYS = 7
# GitHub returns at most 1,000 runs for a filtered /actions/runs query.
RUNS_QUERY_CAP = 1000


def _stamp(moment):
    return f"{moment.astimezone(timezone.utc):%Y-%m-%dT%H:%M:%SZ}"


def fetch_runs(client, repo, start, end=None):
    """Completed runs created in [start, end], fetched in weekly slices.

    A single filtered query is capped at 1,000 results, so a busy repo would
    silently lose its oldest runs. Slices are deduplicated by run id (their
    bounds are inclusive); a slice that reaches the cap raises instead of
    reporting numbers for a shorter window than labelled.
    """
    end = end or datetime.now(timezone.utc)
    runs = {}
    slice_start = start
    while slice_start <= end:
        slice_end = min(slice_start + timedelta(days=RUNS_CHUNK_DAYS), end)
        for run in _fetch_slice(client, repo, slice_start, slice_end):
            runs[run["id"]] = run
        slice_start = slice_end + timedelta(seconds=1)
    return list(runs.values())


def _fetch_slice(client, repo, start, end):
    """One time slice; a slice that hits the cap is halved until it fits."""
    created = f"{_stamp(start)}..{_stamp(end)}"
    batch = list(
        client.paginate(
            f"/repos/{repo}/actions/runs",
            {"status": "completed", "created": created},
            key="workflow_runs",
            max_pages=10,
        )
    )
    if len(batch) < RUNS_QUERY_CAP:
        return batch
    if (end - start).total_seconds() < 2:
        raise GitHubError(f"more than {RUNS_QUERY_CAP} runs at {created}; results would be truncated")
    middle = start + (end - start) / 2
    middle = middle.replace(microsecond=0)
    return _fetch_slice(client, repo, start, middle) + _fetch_slice(
        client, repo, middle + timedelta(seconds=1), end
    )


def fetch_test_job_pairs(client, repo, runs):
    """(workflow_name, job) pairs for every counted run of a tracked workflow."""
    pairs = []
    for run in runs:
        if run.get("name") not in metrics.TEST_JOBS:
            continue
        if not metrics.is_health_run(run):
            continue
        if run.get("conclusion") not in metrics.COUNTED_CONCLUSIONS:
            continue
        jobs = client.paginate(
            f"/repos/{repo}/actions/runs/{run['id']}/jobs", {"filter": "latest"}, key="jobs"
        )
        pairs.extend((run["name"], job) for job in jobs)
    return pairs


def fetch_prs(client, repo, start):
    """PRs created on or after `start`, newest first (stops paging early)."""
    params = {"state": "all", "sort": "created", "direction": "desc"}
    prs = []
    for pr in client.paginate(f"/repos/{repo}/pulls", params):
        if metrics.parse_ts(pr["created_at"]) < start:
            break
        prs.append(pr)
    return prs


def attach_reviews(client, repo, prs):
    for pr in prs:
        if (pr.get("user") or {}).get("login") == metrics.DEPENDABOT_LOGIN:
            pr["reviews"] = []
            continue
        pr["reviews"] = list(client.paginate(f"/repos/{repo}/pulls/{pr['number']}/reviews"))
    return prs


def _section(errors, name, fn):
    """Run one metric; on failure null it and record why under `errors`.

    Any malformed API payload (missing keys, wrong types, unparseable
    timestamps) must only cost this section, never the whole build.
    """
    try:
        return fn()
    except GitHubError as exc:
        errors[name] = str(exc)
    except (AttributeError, KeyError, TypeError, ValueError) as exc:
        errors[name] = f"{type(exc).__name__}: {exc}"
    return None


def collect(client, repo, now, window_days=WINDOW_DAYS):
    start = now - timedelta(days=window_days)
    errors: dict[str, str] = {}

    runs = _section(errors, "workflows", lambda: fetch_runs(client, repo, start, now))
    workflows = None
    if runs is not None:
        workflows = _section(errors, "workflows", lambda: metrics.workflow_success_rates(runs))

    test_jobs = None
    if runs is None:
        errors["test_jobs"] = "workflow runs unavailable"
    else:
        test_jobs = _section(
            errors,
            "test_jobs",
            lambda: metrics.test_job_pass_rates(fetch_test_job_pairs(client, repo, runs)),
        )

    prs = _section(errors, "dependabot", lambda: fetch_prs(client, repo, start))
    dependabot = None
    if prs is not None:
        dependabot = _section(errors, "dependabot", lambda: metrics.dependabot_stats(prs, start))

    review = None
    if prs is None:
        errors["review"] = "pull requests unavailable"
    else:
        review = _section(
            errors,
            "review",
            lambda: metrics.review_turnaround(attach_reviews(client, repo, prs), start),
        )

    return {
        "generated_at": now.isoformat(timespec="seconds"),
        "window": {
            "days": window_days,
            "start": start.isoformat(timespec="seconds"),
            "end": now.isoformat(timespec="seconds"),
        },
        "workflows": workflows,
        "test_jobs": test_jobs,
        "dependabot": dependabot,
        "review": review,
        "errors": errors,
    }


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", default=DEFAULT_OUTPUT)
    parser.add_argument("--days", type=int, default=WINDOW_DAYS)
    args = parser.parse_args(argv)

    repo = os.environ.get("GITHUB_REPOSITORY")
    if not repo:
        print("GITHUB_REPOSITORY is not set", file=sys.stderr)
        return 2

    client = GitHubClient(token=os.environ.get("GITHUB_TOKEN"))
    data = collect(client, repo, datetime.now(timezone.utc), args.days)

    output = Path(args.output)
    output.parent.mkdir(parents=True, exist_ok=True)
    output.write_text(json.dumps(data, indent=2) + "\n")
    for name, message in data["errors"].items():
        print(f"::warning::ci-health: {name} unavailable: {message}")
    print(f"Wrote {output}")
    sections = ("workflows", "test_jobs", "dependabot", "review")
    if all(data[name] is None for name in sections):
        print("::error::ci-health: every metric section failed")
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
