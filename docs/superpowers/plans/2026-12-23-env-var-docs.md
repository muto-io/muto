# Env Var Docs Cleanup Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The docs name only environment variables and components that exist, and CI fails when a new unknown `MUTO_*` name appears (issue #84).

**Architecture:** A Go test in `test/docs` compares `MUTO_*` names in the docs with quoted literals in the Go code. It is written first, drives the doc edits, and is committed once it passes.

**Tech Stack:** Go standard library `testing`, Markdown, mkdocs 1.6.

**Spec:** `docs/superpowers/specs/2026-12-23-env-var-docs-design.md`

## Global Constraints

- No Go code changes outside `test/docs/`. No new settings, and nothing marked "planned".
- Keep accurate material (resource limits, scaling, monitoring). Replace a removed section with at most a short statement of real behavior.
- Settings for example agents and third-party containers stay.
- Facts that replacement text may rely on:
  - Operator reads: `MUTO_PLATFORM`, `MUTO_NAMESPACE`, `MUTO_LOG_LEVEL`, `MUTO_LOG_FORMAT`, `MUTO_METRICS_BIND_ADDRESS`, `MUTO_HEALTH_PROBE_BIND_ADDRESS`, `MUTO_A2A_GATEWAY_IMAGE`, `CF_API_URL`, `CF_USERNAME`, `CF_PASSWORD`, `CF_ISOLATION_TIER`, `CF_SHARED_ORG`, `OTEL_*`.
  - Reconcilers have no tunable workers, intervals, retries, backoff or job timeout.
  - The operator has no leader election (`newManager` in `cmd/muto-operator/main.go`): never advise running more than one replica in rewritten text.
  - `AgentJob` agents have only `role`, `image`, `command`, `maxReplicas`: no `resources`.
  - `muto-mcp` speaks stdio and is not deployed as a service. There is no `muto-agent` binary.
- Commits: conventional style with `Refs #84`. No `Co-Authored-By` trailer or generated-by footer.

## Review Focus

- Wildcards in prose (`MUTO_*`, `MUTO_TLS_*`, `MUTO_WEBHOOK*`): the check ignores them (Task 1 test).
- A fake name in a Go comment or inside a longer string: it must not count as known (Task 1 test).
- A link or anchor into a removed page or section: `mkdocs build` reports no new warning (Task 5).
- A `kubectl`/`cf` command block left with a dangling `\` or no arguments after a line is removed: every edited block is still runnable (Tasks 2–4, read the diff).
- Text that still says to tune something whose variable is gone ("reconciler workers", "poll interval", "profiling"): none remains (Task 5 grep).

---

### Task 1: Docs env var check

**Files:**
- Create: `test/docs/env_vars_test.go` (package `docs_test`)

**Interfaces:**
- Produces: `TestDocsNameOnlyKnownEnvVars`, run with `go test ./test/docs/ -count=1`. Helpers `mutoNames(line string) []string` and `knownNames(goSource string) []string`.

- [ ] **Step 1: Write the scanner tests**

```go
func TestMutoNames(t *testing.T) {
	line := "`MUTO_ROLE` MUTO_A=1 MUTO_*, MUTO_TLS_*, MUTO_WEBHOOK* MUTO_<NAME> XMUTO_B"
	want := []string{"MUTO_ROLE", "MUTO_A"}
	if got := mutoNames(line); !slices.Equal(got, want) {
		t.Errorf("mutoNames() = %v, want %v", got, want)
	}
}

func TestKnownNames(t *testing.T) {
	src := "// MUTO_COMMENT\nos.Getenv(\"MUTO_REAL\")\nerr(\"set MUTO_INSIDE first\")"
	want := []string{"MUTO_REAL"}
	if got := knownNames(src); !slices.Equal(got, want) {
		t.Errorf("knownNames() = %v, want %v", got, want)
	}
}
```

- [ ] **Step 2: Implement the helpers and `TestDocsNameOnlyKnownEnvVars(t *testing.T)`**

`mutoNames`: matches of `\bMUTO_[A-Z0-9_]*`, dropping any followed by `*` or ending in `_`. `knownNames`: captures of `"(MUTO_[A-Z0-9_]+)"`.

The docs test walks from repo root `../..`:
- known: every `*.go` file except `env_vars_test.go`;
- checked: `docs/**` files ending `.md`, `.yaml`, `.yml` (skip `docs/superpowers`), `README.md`, `CONTRIBUTING.md`, `deploy/**/*.md`;
- one `t.Errorf("%s:%d: %s is not read or set by any Go code", path, line, name)` per hit;
- `t.Fatal` if the known set or the checked file list is empty, so a wrong root can't pass silently.

- [ ] **Step 3: Run it**

Run: `go test ./test/docs/ -count=1`
Expected: the scanner tests pass; `TestDocsNameOnlyKnownEnvVars` FAILS, listing `file:line: NAME`.

Leave the file uncommitted until Task 5. Tasks 2–4 use this output as their checklist.

### Task 2: Reconciler and API pages

**Files:**
- Delete: `docs/configuration/reconcilers.md`
- Modify: `mkdocs.yml` (nav), `docs/configuration/reconciler-config.md:9`, `docs/api/reconcilers.md` ("Reconciler Configuration" section, about line 105), `docs/api/index.md` ("API Rate Limits & Quotas", about line 330)

- [ ] **Step 1: Delete the duplicate page and fix the nav**

In `mkdocs.yml`: "Reconcilers" under Configuration → `configuration/reconciler-config.md`; "Environment Variables" → `configuration/environment-variables.md`.

- [ ] **Step 2: Rewrite the three sections**

- `reconciler-config.md`: drop the variable names and "older drafts" history; keep that there is nothing to tune.
- `api/reconcilers.md`: replace the code block with one sentence linking to `../configuration/reconciler-config.md` and `../configuration/environment-variables.md`.
- `api/index.md`: Muto enforces no jobs-per-tenant limit and sends no webhooks. Remove those two rows.

- [ ] **Step 3: Verify**

Run: `go test ./test/docs/ -count=1 2>&1 | grep -E 'docs/(api|configuration/reconciler)'`
Expected: no output.
Run: `grep -rn 'configuration/reconcilers\.md\|env-vars\.md' docs mkdocs.yml --exclude-dir=superpowers`
Expected: no output.

- [ ] **Step 4: Commit**

```bash
git add -A mkdocs.yml docs/api docs/configuration
git commit -m "docs: remove reconciler settings that don't exist

Refs #84"
```

### Task 3: Operations and development pages

**Files:**
- Modify: `docs/operations/performance-tuning.md`, `docs/operations/faqs.md`, `docs/operations/troubleshooting.md`, `docs/development/cicd.md`

- [ ] **Step 1: `performance-tuning.md`**

- "Reconciler Tuning" (whole section, including workload profiles): replace with a short statement that nothing is tunable and only one replica is supported, linking to `reconciler-config.md`.
- "Connection Pooling", "Performance Profiling": remove. Muto has neither.
- "Agent Pod Resources": remove the variables and the per-job YAML; say `AgentJob` has no resource fields.
- "Horizontal Scaling": replace "Multiple Operator Replicas" with the no-leader-election statement; keep "Node Scaling".
- "Optimization Checklist": drop the reconciler workers, poll interval, connection pooling, multiple replicas, node affinity and profiling items.
- "Common Optimization Scenarios": keep only advice that works (operator CPU/memory limits, message bus scaling, checking jobs); drop a scenario with none left.
- Keep NATS, Kafka, topic, operator resources, load testing and metrics sections. Fix the Overview's "Reconciler configuration" bullet.

- [ ] **Step 2: `faqs.md` and `troubleshooting.md`**

- `faqs.md` "scale for high throughput" and "too much CPU": remove the worker, interval and replica steps; renumber; keep message bus, cluster capacity and resource advice.
- `troubleshooting.md`: remove the scheduler ConfigMap and worker-count check in "Case 2", the CPU "Solutions" variables (use operator CPU limits), memory profiling, and `MUTO_COMPLETED_JOB_TTL_SECONDS` (use `AgentJob.spec.ttlAfterCompletion`).

- [ ] **Step 3: `cicd.md` "E2E Tests Timeout"**

Remove `MUTO_TEST_TIMEOUT`. The real limits are the `-timeout` flags on `test-integration-k8s` and `test-integration-cf` in the `Makefile`.

- [ ] **Step 4: Verify**

Run: `go test ./test/docs/ -count=1 2>&1 | grep -E 'docs/(operations|development)'`
Expected: no output.

- [ ] **Step 5: Commit**

```bash
git add docs/operations docs/development
git commit -m "docs: remove tuning settings the operator doesn't read

Refs #84"
```

### Task 4: CloudFoundry pages

**Files:**
- Modify: `docs/deployment/cloudfoundry/configuration.md`, `docs/deployment/cloudfoundry/install.md`

Unprefixed names are not covered by the test; this task is checked by grep.

- [ ] **Step 1: `configuration.md`**

- "Core Configuration" and both manifests: only variables from Global Constraints; `CF_API_ENDPOINT` → `CF_API_URL`; drop `CF_ORG`, `CF_SPACE`, `CF_SKIP_SSL_VALIDATION`, `MUTO_API_PORT`.
- Remove "Message Bus Configuration", "Reconciler Configuration", "Resource Management" and "Application Performance Monitoring".
- "Logging Configuration" stays.

- [ ] **Step 2: `install.md`**

- Manifest: drop `MUTO_ORG`, `MUTO_MESSAGEBUS_TYPE`.
- "Step 5: Deploy MCP Server": replace with a note that `muto-mcp` runs over stdio and is not deployed to CF.
- "Step 6: Configure Tenants" (worker manifests): replace with a note that the operator creates runner apps itself and sets `MUTO_TENANT` and `MUTO_ROLE`. Keep any `Tenant` resource content.
- Fix later references to removed things (`env | grep NATS_URL`, `cf delete muto-mcp`, `tenant-a-worker`) and step numbering.

- [ ] **Step 3: Verify**

Run: `grep -nE 'CF_API_ENDPOINT|CF_ORG\b|CF_SPACE|CF_SKIP|NATS_|KAFKA_|RECONCILER_|AGENT_(DEFAULT|MAX)|TASK_|LOG_LEVEL:|APM_|MCP_PORT|TENANT_ID|MUTO_(API_PORT|ORG|MESSAGEBUS_TYPE|OPERATOR)' docs/deployment/cloudfoundry/*.md`
Expected: no output (`MUTO_LOG_LEVEL` in prose is fine).

- [ ] **Step 4: Commit**

```bash
git add docs/deployment/cloudfoundry
git commit -m "docs: list only real settings on the CloudFoundry pages

Refs #84"
```

### Task 5: Agent names, leftover webhook, notes, and the check

**Files:**
- Modify: `docs/architecture/agents.md` (about line 373), `docs/architecture/cf.md` (about line 137), `docs/architecture/platform-design.md:127`, `docs/architecture/k8s.md:24`, `docs/deployment/kubernetes/install.md` ("Verify Installation"), `docs/configuration/tls-security.md:7`, `docs/configuration/message-bus-setup.md:9`
- Add: `test/docs/env_vars_test.go` (from Task 1)

- [ ] **Step 1: Agent variable names**

`MUTO_AGENT_ROLE` → `MUTO_ROLE`, `MUTO_TENANT_ID` → `MUTO_TENANT`. In `agents.md`, replace the bus URL with `MUTO_MESSAGEBUS_TOPIC`. In `cf.md`, show only `MUTO_TENANT`, `MUTO_ROLE` and the user's own `PIPELINE_SOURCE` (CF gets no job ID or topic).

- [ ] **Step 2: Webhook leftovers**

Remove the webhook Service, box and pod from the two architecture diagrams and the expected `kubectl get pods` output, keeping ASCII boxes aligned. Remove `reconcilerconfigs.muto.io` from the CRD output and list `agentfleets.muto.io`.

- [ ] **Step 3: Reword the notes**

In `tls-security.md` and `message-bus-setup.md`, use wildcards or plain words in place of fictional full names. Fix any other hit the test still reports the same way as its neighbors.

- [ ] **Step 4: Verify everything**

Run: `make test-unit`
Expected: all packages `ok`, including `test/docs`.
Run: `mkdocs build -d "$(mktemp -d)" 2>&1 | grep WARNING`, and the same on a `git worktree` of `origin/main`
Expected: no warning that is not also on `origin/main`.
Run: `grep -rniE 'reconciler workers|poll interval|worker count|memory profiling|muto-webhook' docs --include=*.md --exclude-dir=superpowers`
Expected: no line that advises or shows them as existing.

- [ ] **Step 5: Commit**

```bash
git add test/docs docs/architecture docs/deployment docs/configuration
git commit -m "docs: fix agent env var names and check MUTO_ variables in CI

Fixes #84"
```
