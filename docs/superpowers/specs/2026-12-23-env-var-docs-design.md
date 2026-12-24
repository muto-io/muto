# Docs: only document env vars that exist (#84)

## Intent
Nobody following the docs should set a variable that does nothing, or look for a component that doesn't exist.

## Goals
- Every `MUTO_*` name in the docs is read or set by the code.
- Agent variable names match what the adapters set.
- CI fails when the docs name an unknown `MUTO_*` variable.

## Non-goals
- No new operator settings, and nothing marked "planned": no open issue asks for any.
- No general audit of other inaccurate docs outside the affected sections.

## Already done on `main`
Single reference page (`configuration/environment-variables.md`), TLS page rewrite, blue-green section removed.

## Approaches
- **A. Delete only the offending lines.** Smallest diff, but leaves advice to tune things that can't be tuned.
- **B. Rewrite affected sections and add a CI check. Chosen.** Leaves accurate docs and stops regressions.
- **C. Delete the worst pages.** Quick, but loses accurate material.

## Changes
- Remove sections built on fictional settings; where needed, one line on real behavior. Keep accurate material (resource limits, scaling, monitoring). Affected: `api/index.md`, `api/reconcilers.md`, `operations/{performance-tuning,faqs,troubleshooting}.md`, `deployment/cloudfoundry/{configuration,install}.md`, `development/cicd.md`.
- Delete `configuration/reconcilers.md`; `reconciler-config.md` covers it accurately. Point the `mkdocs.yml` nav there and fix any links.
- Point the nav's "Environment Variables" entry at `environment-variables.md` (`env-vars.md` no longer exists).
- Remove unread unprefixed operator settings by hand (e.g. `RECONCILER_WORKERS`, `NATS_URL`, `LOG_LEVEL`, `CF_API_ENDPOINT` → `CF_API_URL` on the CF pages). Variables that belong to example agents or third-party containers stay.
- Agent names: `MUTO_AGENT_ROLE` → `MUTO_ROLE`, `MUTO_TENANT_ID` → `MUTO_TENANT`; drop bus URL variables in favor of `MUTO_MESSAGEBUS_TOPIC` / `MUTO_A2A_GATEWAY` where the docs present them as provided by Muto.
- Remove the leftover webhook component in `deployment/kubernetes/install.md` (and its nonexistent `reconcilerconfigs` CRD), `architecture/platform-design.md` and `architecture/k8s.md`.
- Reword "X isn't read" notes so they don't spell out fictional names (wildcards such as `MUTO_TLS_*` are fine).

## CI check
`test/docs/env_vars_test.go`, run by the existing `make test-unit`:
- Known names: quoted `"MUTO_…"` literals in the repo's Go files, so there is no list to maintain.
- Checked: `docs/` (except `docs/superpowers/`), `README.md`, `CONTRIBUTING.md`, `deploy/**/*.md`.
- Names ending in a wildcard are ignored. A failure lists file, line and name.
- Limit: unprefixed variables aren't checked.

## Verification
The test fails before the doc edits and passes after; `make test-unit` and `mkdocs build` succeed with no new broken-link warnings.
