# Muto Helm Chart Reference

What the `deploy/helm/muto` chart actually contains and installs today.

## Chart Overview

- **Chart name:** `muto`
- **Chart version:** `0.1.0` (`Chart.yaml` `version`)
- **App version:** `latest` in the repository (`Chart.yaml` `appVersion` - the default image tag; see [Image](#image)). A released chart has the release's version instead, and the same chart version
- **Published to:** nowhere yet. `.github/workflows/release.yml`'s `publish-helm` job pushes the chart to `oci://ghcr.io/muto-io/charts`, but only on a `v*.*.*` tag push, and there is no such tag so far. Install it from a clone of the repository:

```bash
git clone https://github.com/muto-io/muto.git
cd muto
helm show values ./deploy/helm/muto > values.yaml
# edit values.yaml
helm install muto-operator ./deploy/helm/muto -f values.yaml -n muto-system --create-namespace
```

## Chart Structure

The chart has exactly these templates (`deploy/helm/muto/templates/`):

| Template | Creates | Gated by |
|---|---|---|
| `deployment-operator.yaml` | One `Deployment` running `muto-operator` | always |
| `serviceaccount.yaml` | `ServiceAccount` for the operator | `serviceAccount.create` |
| `clusterrole.yaml` + `clusterrolebinding.yaml` | Cluster-wide RBAC for the operator (see [Security Configuration](../../configuration/tls-security.md#kubernetes-rbac) for the exact permission table) | `rbac.create` |
| `leader-election-rbac.yaml` | `Role` and `RoleBinding` for the leader election `Lease`, in the release namespace | `rbac.create` |
| `service.yaml` | A `Service` exposing the metrics port | `metrics.enabled` |
| `servicemonitor.yaml` | A Prometheus Operator `ServiceMonitor` | `metrics.enabled` **and** `metrics.serviceMonitor.enabled` |
| `prometheusrule.yaml` | A Prometheus Operator `PrometheusRule` with alerting rules | `metrics.enabled` **and** `metrics.prometheusRule.enabled` |
| `grafana-dashboard.yaml` | A `ConfigMap` with a Grafana dashboard | `metrics.enabled` **and** `metrics.grafanaDashboard.enabled` |
| `crds/tenants.yaml`, `crds/agentjobs.yaml`, `crds/agentfleets.yaml` | The three `muto.io` CRDs (`Tenant`, `AgentJob`, `AgentFleet`) | `installCRDs` |
| `NOTES.txt` | Post-install message (image, namespace, platform, a sample `Tenant` manifest) | n/a |

There is no `muto-mcp` deployment, no webhook `Service`/`ValidatingWebhookConfiguration`/`MutatingWebhookConfiguration`, no `ConfigMap` other than the dashboard, no `PodDisruptionBudget`, and no `NetworkPolicy` template in this chart. `muto-mcp` runs over stdio (see its own docs) and isn't deployed by this chart at all.

## Values Reference

The real top-level keys in `values.yaml`:

```yaml
replicaCount: 1

image:
  repository: ghcr.io/muto-io/muto-operator
  tag: ""              # defaults to .Chart.AppVersion ("latest") when empty
  pullPolicy: IfNotPresent

imagePullSecrets: []
nameOverride: ""
fullnameOverride: ""

serviceAccount:
  create: true
  name: ""
  annotations: {}

rbac:
  create: true

installCRDs: true       # set false if CRDs are managed externally (e.g. GitOps)

env:                     # becomes the operator container's env vars - see Environment Variables below
  MUTO_PLATFORM: k8s
  MUTO_NAMESPACE: default
  MUTO_LOG_LEVEL: info
  MUTO_LOG_FORMAT: json
  CF_API_URL: ""
  CF_ISOLATION_TIER: dedicated
  CF_SHARED_ORG: ""

cf:
  existingSecret: ""     # Secret with CF_USERNAME and CF_PASSWORD, for MUTO_PLATFORM=cf

resources:
  limits: { cpu: 500m, memory: 128Mi }
  requests: { cpu: 100m, memory: 64Mi }

metrics:
  enabled: true
  port: 8080
  serviceMonitor:
    enabled: false
    interval: 30s
    additionalLabels: {}
  prometheusRule:
    enabled: false
    additionalLabels: {}
  grafanaDashboard:
    enabled: false
    additionalLabels:
      grafana_dashboard: "1"

healthProbe:
  port: 8081

nodeSelector: {}
tolerations: []
affinity: {}
```

That's the entire schema - there is no `operator.*`, `webhook.*`, `messagebus.*`, `persistence.*`, `backup.*`, `networkPolicy.*`, `ingress.*`, `podSecurityPolicy.*`, `securityContext.*`, `podDisruptionBudget.*`, or `labels`/`podAnnotations` key. Setting any of those via `--set` or an extra values file is a no-op (Helm ignores unknown keys by default).

### Image

`image.tag` is empty by default, which makes the template fall back to `.Chart.AppVersion`: the release's version in a released chart, `"latest"` when you install from a clone. Pin a real version in that case for production. `release.yml` publishes an image for each commit on `main`, tagged with its short hash; version tags such as `0.1.0` will only exist once there is a release:

```yaml
image:
  tag: "sha-abc1234"
```

### `env`

Every key under `env` becomes a literal env var on the operator container (empty values are skipped). This is the same variable set documented in [Environment Variables](../../configuration/environment-variables.md) - the chart doesn't introduce any chart-specific naming for them. `MUTO_METRICS_BIND_ADDRESS` and `MUTO_HEALTH_PROBE_BIND_ADDRESS` are set separately by the template from `metrics.port`/`healthProbe.port`/`metrics.enabled`, not from the `env` map, and `MUTO_LEADER_ELECT` is always `true`.

### Metrics and health probes

`metrics.enabled: false` sets `MUTO_METRICS_BIND_ADDRESS=0`, which disables the metrics server entirely (not just the Service/annotations). `metrics.port` and `healthProbe.port` set the port the operator listens on, along with the container port, and for metrics the Service port and the scrape annotation. The probes follow `healthProbe.port`. See [Monitoring and Observability](../../operations/monitoring-observability.md) for what's actually exported.

## CRDs

`installCRDs: true` (default) installs the three CRDs listed above as part of the release. `helm upgrade` updates them. They carry `helm.sh/resource-policy: keep`, so `helm uninstall` leaves them in place, along with your `Tenant`s, `AgentJob`s and `AgentFleet`s.

Deleting an object that is left behind leaves it in `Terminating` if it has a Muto finalizer. An `AgentJob` disappears once an operator runs again. A `Tenant` doesn't, with or without an operator: [remove its finalizer](../../api-reference/crd-types.md#deletion).

If you install again, use the same release name and namespace. Helm refuses to take over CRDs that belong to another release, unless you set `installCRDs: false`.

If another tool (e.g. a GitOps controller) manages CRDs for you, install with `installCRDs: false` and apply the files in `deploy/crds/` through that tool instead.

### Releases installed from an older chart

Older chart versions don't set the annotation, and with them `helm uninstall` deletes the CRDs **and every object of those kinds**. Check your release with:

```bash
helm get manifest muto-operator -n muto-system | grep resource-policy
```

If this prints nothing, upgrade to a current chart with `installCRDs` left at `true` before you uninstall or set it to `false`. Going straight to `installCRDs: false` deletes the CRDs.

## Upgrading and Uninstalling

Standard Helm operations, run from an updated clone. Read the notes in [Upgrade Muto](./install.md#upgrade-muto) and [Uninstall Muto](./install.md#uninstall-muto) first:

```bash
git pull
helm upgrade muto-operator ./deploy/helm/muto -f values.yaml -n muto-system
kubectl rollout status deployment/muto-operator -n muto-system

helm rollback muto-operator -n muto-system   # revert to the previous release
helm uninstall muto-operator -n muto-system  # keeps the CRDs, see above
```

Because the chart has no `PodDisruptionBudget` and `replicaCount` defaults to `1`, a single replica has no standby. With more replicas, one leads and the others wait to take over.

## Known Limitations

- No TLS, mTLS, or webhook support - see [Security Configuration](../../configuration/tls-security.md).
- No persistence/backup values - the operator is stateless (all state lives in the K8s API server via the CRDs).
- No `NetworkPolicy` or `Ingress` templates - add your own if you need them.
- No `PodDisruptionBudget`, pod affinity/anti-affinity presets, or `securityContext` values beyond the bare `nodeSelector`/`tolerations`/`affinity` passthroughs already listed above.
