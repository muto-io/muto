# Deploying Muto on Cloud Foundry

The Muto operator runs as a long-lived CF app using the binary buildpack.
It has no HTTP route (`no-route: true`) and uses process health checks.

## Prerequisites

- CF CLI installed and logged in (`cf login`)
- A CF space with the binary buildpack available
- CF API credentials for the CF adapter (the operator manages CF tasks for agent workloads)
- A Kubernetes cluster, plus `kubectl` and `helm` with admin access to it

## Cluster access

Tenants and AgentJobs are Kubernetes objects, so the operator needs a cluster
in CF mode too. Only the agents run on CF.

Run these from the repository root, with `kubectl` pointing at that cluster.
They install the CRDs, create a service account with the permissions from the
Helm chart, and write a kubeconfig for it to `muto-kubeconfig`.

```bash
kubectl apply -f deploy/crds/
kubectl create namespace muto-system
helm template muto deploy/helm/muto -n muto-system \
  --show-only templates/serviceaccount.yaml \
  --show-only templates/clusterrole.yaml \
  --show-only templates/clusterrolebinding.yaml | kubectl apply -f -
kubectl apply -f - <<'EOF'
apiVersion: v1
kind: Secret
metadata:
  name: muto-operator-token
  namespace: muto-system
  annotations:
    kubernetes.io/service-account.name: muto
type: kubernetes.io/service-account-token
EOF

server=$(kubectl config view --raw --minify --flatten -o jsonpath='{.clusters[0].cluster.server}')
ca=$(kubectl config view --raw --minify --flatten -o jsonpath='{.clusters[0].cluster.certificate-authority-data}')
# Wait for Kubernetes to add the token
until token=$(kubectl -n muto-system get secret muto-operator-token -o jsonpath='{.data.token}' | base64 -d) &&
  [ -n "$token" ]; do sleep 1; done

(umask 077; cat > muto-kubeconfig <<EOF
apiVersion: v1
kind: Config
clusters:
  - name: muto
    cluster:
      server: $server
      certificate-authority-data: $ca
users:
  - name: muto
    user:
      token: $token
contexts:
  - name: muto
    context:
      cluster: muto
      user: muto
current-context: muto
EOF
)
```

At startup, [`.profile`](.profile) decodes `KUBECONFIG_B64` into the file named
by `KUBECONFIG`. Without it, the app does not start.

- **The app must reach `server`**, so it can't be `127.0.0.1`. If CF security
  groups block it, an admin has to allow it. With this `rules.json`, using your
  API server's IP and port:

  ```json
  [{ "protocol": "tcp", "destination": "203.0.113.10", "ports": "6443" }]
  ```

  ```bash
  cf create-security-group muto-k8s rules.json
  cf bind-security-group muto-k8s <org> --space <space>
  ```

- **Use this token kubeconfig.** Kubeconfigs that call a login plugin (GKE, EKS
  and the like) don't work in the CF container.
- **The token is readable** by anyone who can read the app's environment. To
  replace it, delete the `muto-operator-token` Secret, run the commands above
  again, set `KUBECONFIG_B64` and run `cf restart muto-operator`.

## Steps

### 1. Build the Linux binary

```bash
GOOS=linux GOARCH=amd64 make build
```

### 2. Push and start

Push without starting, because the operator needs the variables below to start.
Never commit credentials or the kubeconfig to `manifest.yml`.

```bash
cp deploy/cf/.profile bin/
cf push -f deploy/cf/manifest.yml -p bin/ --no-start
cf set-env muto-operator KUBECONFIG_B64 "$(base64 < muto-kubeconfig | tr -d '\n')"
cf set-env muto-operator CF_API_URL https://api.cf.example.com
cf set-env muto-operator CF_USERNAME muto-service
cf set-env muto-operator CF_PASSWORD your-password
cf start muto-operator
rm muto-kubeconfig
```

### 3. Verify the operator is running

```bash
cf app muto-operator
cf logs muto-operator --recent
```

## Configuration Reference

| Env var | Description | Default |
|---|---|---|
| `MUTO_PLATFORM` | Platform adapter (`cf` or `k8s`) | `cf` |
| `KUBECONFIG` | Path `.profile` writes the kubeconfig to | `/home/vcap/app/kubeconfig` |
| `KUBECONFIG_B64` | Base64-encoded kubeconfig for the cluster | required |
| `CF_API_URL` | CF API endpoint | required |
| `CF_USERNAME` | CF username | required |
| `CF_PASSWORD` | CF password | required |
| `CF_ISOLATION_TIER` | `dedicated` (org per tenant) or `shared` (space per tenant) | `dedicated` |
| `CF_SHARED_ORG` | Org name when `CF_ISOLATION_TIER=shared` | - |

## Agent runner apps

Muto runs each agent as a CF task on a runner app.

- **Your own runner app**: if a staged app named `muto-<tenant>-<role>` exists,
  Muto runs `command` in it and ignores the role's `image`. Push it with, for
  example, `cf push muto-<tenant>-<role> --task` (CF CLI v8).
- **Otherwise, with `image`**: Muto pushes the image as a Docker app named
  `muto-<tenant>-<role>-<hash>`, stages it, and runs `command` in it. This needs
  `cf enable-feature-flag diego_docker`. The AgentJob stays `Pending` while CF
  stages the image. Muto does not delete these apps, so remove ones you no
  longer use, for example after changing image tags.

The tenant's org and space must already exist.

## Updating

Push with the manifest that you deployed with. `cf push` sets every variable in
the manifest to the value there, and the `deploy/cf/manifest.yml` in the
repository has `CF_ISOLATION_TIER: dedicated`. With another tier than before,
Muto looks for the tenants' spaces in the wrong orgs.

Variables that are only set with `cf set-env`, such as the credentials and
`KUBECONFIG_B64`, stay as they are.

If you changed `deploy/cf/manifest.yml` in your clone, copy it to a place outside
the clone before you check out another version. Then, with the version you want
checked out and the operator's space targeted:

```bash
GOOS=linux GOARCH=amd64 make build
cp deploy/cf/.profile bin/
cf push -f <your-manifest.yml> -p bin/
```
