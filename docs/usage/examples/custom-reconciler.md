# Example: Building Custom Reconcilers

Learn how to extend Muto with custom reconciliation logic for domain-specific orchestration.

## Overview

Reconcilers are the heart of Muto. They implement control loops that watch for state changes and take actions to reach desired state. Muto has no plugin mechanism for them, and doesn't need one: tenants and jobs are Kubernetes resources, so your own controller can watch and create them too. This example builds one that runs beside the Muto operator.

## Understanding Reconcilers

A reconciler follows this pattern:

```
Watch Events → Detect Drift → Take Action → Verify → Repeat
```

Example: `AgentJobReconciler`:
- **Watch**: Monitor for new/changed AgentJob resources
- **Detect Drift**: The job lists an agent that hasn't been started
- **Take Action**: Create its Pod
- **Verify**: Record the agent in the job's status
- **Repeat**: Check the agents every 5 seconds until they have finished

## Reconciler Interface

Muto uses [controller-runtime](https://pkg.go.dev/sigs.k8s.io/controller-runtime). A reconciler implements its `reconcile.Reconciler` interface, in short:

```go
type Reconciler interface {
	Reconcile(ctx context.Context, req Request) (Result, error)
}

// Request identifies the resource to reconcile
type Request struct {
	types.NamespacedName // Namespace and Name
}

// Result controls when the resource is reconciled again
type Result struct {
	RequeueAfter time.Duration // 0: only when something changes
	// ...
}
```

If `Reconcile` returns an error, it is called again after a growing pause.

## Example: Job Monitor

Muto has no maximum run time for jobs. Let's build a reconciler that alerts when a job runs longer than a threshold.

You need a running Muto operator, as in the [Quick Start](../../getting-started/quick-start.md), and a checkout of the Muto repository. The new program goes into its own directory there, `cmd/job-monitor`, so that it can use the dependencies in Muto's `go.mod`.

### Step 1: Define the CRD

The thresholds come from a custom resource of our own. It uses its own API group, here `example.com`; `muto.io` is reserved for Muto. Save this as `cmd/job-monitor/crd.yaml`:

```yaml
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: jobmonitoringpolicies.example.com
spec:
  group: example.com
  scope: Namespaced
  names:
    kind: JobMonitoringPolicy
    listKind: JobMonitoringPolicyList
    plural: jobmonitoringpolicies
    singular: jobmonitoringpolicy
  versions:
    - name: v1
      served: true
      storage: true
      schema:
        openAPIV3Schema:
          type: object
          required: [spec]
          properties:
            spec:
              type: object
              required: [maxDurationMinutes]
              properties:
                maxDurationMinutes:   # Alert when a job runs longer
                  type: integer
                  minimum: 1
                webhookURL:           # Optional: where to POST alerts
                  type: string
```

The Go types for it:

```go
// cmd/job-monitor/policy.go
package main

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var policyVersion = schema.GroupVersion{Group: "example.com", Version: "v1"}

type JobMonitoringPolicy struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              JobMonitoringPolicySpec `json:"spec"`
}

type JobMonitoringPolicySpec struct {
	MaxDurationMinutes int    `json:"maxDurationMinutes"`
	WebhookURL         string `json:"webhookURL,omitempty"`
}

type JobMonitoringPolicyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []JobMonitoringPolicy `json:"items"`
}

// controller-gen can generate the DeepCopyObject methods for larger types.

func (p *JobMonitoringPolicy) DeepCopyObject() runtime.Object {
	out := *p
	p.ObjectMeta.DeepCopyInto(&out.ObjectMeta)
	return &out
}

func (l *JobMonitoringPolicyList) DeepCopyObject() runtime.Object {
	out := *l
	l.ListMeta.DeepCopyInto(&out.ListMeta)
	out.Items = make([]JobMonitoringPolicy, len(l.Items))
	for i := range l.Items {
		out.Items[i] = *l.Items[i].DeepCopyObject().(*JobMonitoringPolicy)
	}
	return &out
}

func addPolicyToScheme(scheme *runtime.Scheme) error {
	scheme.AddKnownTypes(policyVersion, &JobMonitoringPolicy{}, &JobMonitoringPolicyList{})
	metav1.AddToGroupVersion(scheme, policyVersion)
	return nil
}
```

### Step 2: Implement the Reconciler

Muto's own types are in `platform/k8s/types/v1alpha1`. A job is `Running` from `status.startedAt` on:

```go
// cmd/job-monitor/reconciler.go
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/muto-io/muto/platform/k8s/types/v1alpha1"
)

// policyName is the policy that applies to all jobs in its namespace.
const policyName = "default"

// JobMonitorReconciler alerts once for each job that runs too long.
type JobMonitorReconciler struct {
	client.Client
	Recorder events.EventRecorder

	// alerted holds the UIDs of jobs already reported. It is lost on a
	// restart, after which jobs that are still running are reported again.
	alerted sync.Map
}

func (r *JobMonitorReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	// Step 1: Fetch the job. If it is gone, there is nothing to do
	job := &v1alpha1.AgentJob{}
	if err := r.Get(ctx, req.NamespacedName, job); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// Step 2: Only running jobs are of interest
	if job.Status.Phase != "Running" || job.Status.StartedAt == nil {
		r.alerted.Delete(job.UID)
		return ctrl.Result{}, nil
	}
	if _, done := r.alerted.Load(job.UID); done {
		return ctrl.Result{}, nil
	}

	// Step 3: Fetch the policy. Without one, the namespace isn't monitored
	policy := &JobMonitoringPolicy{}
	key := types.NamespacedName{Namespace: job.Namespace, Name: policyName}
	if err := r.Get(ctx, key, policy); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// Step 4: If the job is within its limit, come back when that is reached
	limit := time.Duration(policy.Spec.MaxDurationMinutes) * time.Minute
	if remaining := limit - time.Since(job.Status.StartedAt.Time); remaining > 0 {
		return ctrl.Result{RequeueAfter: remaining}, nil
	}

	// Step 5: Alert. A failed webhook returns an error, so it is retried
	log.FromContext(ctx).Info("job exceeded maximum duration", "limit", limit.String())
	if policy.Spec.WebhookURL != "" {
		if err := sendAlert(ctx, policy.Spec.WebhookURL, job, limit); err != nil {
			return ctrl.Result{}, fmt.Errorf("send alert: %w", err)
		}
	}
	r.Recorder.Eventf(job, nil, corev1.EventTypeWarning, "DurationExceeded", "Monitor",
		"Job has been running for more than %s", limit)
	r.alerted.Store(job.UID, true)
	return ctrl.Result{}, nil
}

// sendAlert posts the alert as JSON.
func sendAlert(ctx context.Context, url string, job *v1alpha1.AgentJob, limit time.Duration) error {
	payload, err := json.Marshal(map[string]any{
		"job":        job.Name,
		"namespace":  job.Namespace,
		"tenant":     job.Spec.TenantRef,
		"startedAt":  job.Status.StartedAt,
		"maxMinutes": limit.Minutes(),
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned %s", resp.Status)
	}
	return nil
}

// jobsForPolicy makes a new or changed policy apply to jobs that already run.
func (r *JobMonitorReconciler) jobsForPolicy(ctx context.Context, policy client.Object) []reconcile.Request {
	jobs := &v1alpha1.AgentJobList{}
	if err := r.List(ctx, jobs, client.InNamespace(policy.GetNamespace())); err != nil {
		log.FromContext(ctx).Error(err, "cannot list jobs")
		return nil
	}
	var requests []reconcile.Request
	for i := range jobs.Items {
		requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&jobs.Items[i])})
	}
	return requests
}

func (r *JobMonitorReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("job-monitor").
		For(&v1alpha1.AgentJob{}).
		Watches(&JobMonitoringPolicy{}, handler.EnqueueRequestsFromMapFunc(r.jobsForPolicy)).
		Complete(r)
}
```

### Step 3: Register the Reconciler

The program's `main` creates a manager and registers the reconciler with it. Both sets of types have to be in the scheme:

```go
// cmd/job-monitor/main.go
package main

import (
	"os"

	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/muto-io/muto/platform/k8s/types/v1alpha1"
)

func main() {
	ctrl.SetLogger(zap.New())
	log := ctrl.Log.WithName("job-monitor")

	scheme := runtime.NewScheme()
	utilruntime.Must(v1alpha1.AddToScheme(scheme))
	utilruntime.Must(addPolicyToScheme(scheme))

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme: scheme,
		// Not 8080, which a Muto operator on the same machine uses
		Metrics: metricsserver.Options{BindAddress: ":8082"},
	})
	if err != nil {
		log.Error(err, "unable to create manager")
		os.Exit(1)
	}

	if err := (&JobMonitorReconciler{
		Client:   mgr.GetClient(),
		Recorder: mgr.GetEventRecorder("job-monitor"),
	}).SetupWithManager(mgr); err != nil {
		log.Error(err, "unable to create controller")
		os.Exit(1)
	}

	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		log.Error(err, "manager stopped")
		os.Exit(1)
	}
}
```

### Step 4: Run and Test

Install the CRD and start the program. It uses your current kubectl context, and stays in the foreground:

```bash
kubectl apply -f cmd/job-monitor/crd.yaml
go run ./cmd/job-monitor
```

In another terminal, create a Tenant and wait for its namespace:

```bash
kubectl apply -f - << 'YAML'
apiVersion: muto.io/v1alpha1
kind: Tenant
metadata:
  name: tenant-a
spec:
  namespace: tenant-a
  isolationTier: shared
  messageBus:
    type: nats
YAML
kubectl wait tenant/tenant-a --for=jsonpath='{.status.ready}'=true --timeout=60s
```

Then create a policy with a limit of one minute, and a job that runs longer. The job uses a web server, because that never exits by itself:

```bash
kubectl apply -f - << 'YAML'
apiVersion: example.com/v1
kind: JobMonitoringPolicy
metadata:
  name: default
  namespace: tenant-a
spec:
  maxDurationMinutes: 1
---
apiVersion: muto.io/v1alpha1
kind: AgentJob
metadata:
  name: long-running-job
  namespace: tenant-a
spec:
  tenantRef: tenant-a
  trigger:
    type: manual
  agents:
    - role: server
      image: nginx:alpine
YAML
```

After a minute, the job has a `DurationExceeded` event:

```bash
kubectl describe agentjob long-running-job -n tenant-a
```

To get alerts elsewhere too, set `spec.webhookURL` to a URL that accepts a JSON `POST` and that the program can reach.

To clean up, stop the program with Ctrl+C, then:

```bash
kubectl delete agentjob long-running-job -n tenant-a
kubectl delete -f cmd/job-monitor/crd.yaml    # also deletes the policies
```

If you created the Tenant only for this example, delete it too. Its finalizer has to be removed by hand, see [Tenant deletion](../../api-reference/crd-types.md#deletion):

```bash
kubectl delete tenant tenant-a --wait=false
kubectl patch tenant tenant-a --type merge -p '{"metadata":{"finalizers":null}}'
kubectl delete namespace tenant-a             # deletes everything in it
```

### Step 5: Run It in the Cluster

For permanent use, run the program as a Deployment. Save this as `cmd/job-monitor/Dockerfile`:

```dockerfile
FROM golang:1.27-alpine AS builder
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -o /bin/job-monitor ./cmd/job-monitor

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /bin/job-monitor /job-monitor
ENTRYPOINT ["/job-monitor"]
```

Build the image in the root of the repository, and push it to a registry that your cluster can pull from:

```bash
docker build -t registry.example.com/job-monitor:v1 -f cmd/job-monitor/Dockerfile .
docker push registry.example.com/job-monitor:v1

# Or, for the kind cluster from the Quick Start, instead of the push:
kind load docker-image registry.example.com/job-monitor:v1 --name muto-dev
```

The program gets its own ServiceAccount in the namespace `muto-system`. It needs these permissions, saved as `cmd/job-monitor/rbac.yaml`:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: job-monitor
rules:
  - apiGroups: ["muto.io"]
    resources: ["agentjobs"]
    verbs: ["get", "list", "watch"]
  - apiGroups: ["example.com"]
    resources: ["jobmonitoringpolicies"]
    verbs: ["get", "list", "watch"]
  - apiGroups: ["events.k8s.io"]
    resources: ["events"]
    verbs: ["create", "patch"]
```

And this is the Deployment, `cmd/job-monitor/deployment.yaml`:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: job-monitor
  namespace: muto-system
spec:
  replicas: 1    # the program has no leader election
  strategy:
    type: Recreate
  selector:
    matchLabels:
      app: job-monitor
  template:
    metadata:
      labels:
        app: job-monitor
    spec:
      serviceAccountName: job-monitor
      containers:
        - name: job-monitor
          image: registry.example.com/job-monitor:v1
```

The namespace `muto-system` exists if you installed Muto with Helm. If the operator runs on your machine, as in the Quick Start, create it first with `kubectl create namespace muto-system`. Then install everything, including the CRD that the cleanup in step 4 deleted:

```bash
kubectl apply -f cmd/job-monitor/crd.yaml
kubectl apply -f cmd/job-monitor/rbac.yaml
kubectl create serviceaccount job-monitor -n muto-system
kubectl create clusterrolebinding job-monitor \
  --clusterrole=job-monitor --serviceaccount=muto-system:job-monitor
kubectl apply -f cmd/job-monitor/deployment.yaml
kubectl rollout status deployment/job-monitor -n muto-system
kubectl logs -n muto-system deployment/job-monitor
```

Don't add your rules to the operator's ClusterRole `muto-operator`: the Helm chart manages it.

## Common Reconciler Patterns

These have the same structure as the job monitor. They write to resources, so their ClusterRole needs the verbs named with each.

### Pattern 1: Default Cleanup

Jobs without `ttlAfterCompletion` stay forever. This sets it on finished jobs, and the Muto operator then deletes them. It needs `patch` on `agentjobs`:

```go
func (r *DefaultTTLReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	job := &v1alpha1.AgentJob{}
	if err := r.Get(ctx, req.NamespacedName, job); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	finished := job.Status.Phase == "Succeeded" || job.Status.Phase == "Failed"
	if !finished || job.Spec.TTLAfterCompletion > 0 {
		return ctrl.Result{}, nil
	}

	before := job.DeepCopy()
	job.Spec.TTLAfterCompletion = 86400 // 1 day
	return ctrl.Result{}, r.Patch(ctx, job, client.MergeFrom(before))
}
```

### Pattern 2: Resubmit Failed Jobs

Muto doesn't retry jobs. This submits a failed job once more under a new name, if it has the label `example.com/retry: "true"`. The copy doesn't get the label, so it isn't retried again. It needs `create` on `agentjobs`:

```go
func (r *RetryReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	job := &v1alpha1.AgentJob{}
	if err := r.Get(ctx, req.NamespacedName, job); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if job.Status.Phase != "Failed" || job.Labels["example.com/retry"] != "true" {
		return ctrl.Result{}, nil
	}

	retry := &v1alpha1.AgentJob{
		ObjectMeta: metav1.ObjectMeta{
			Name:      job.Name + "-retry", // at most 63 characters
			Namespace: job.Namespace,
		},
		Spec: *job.Spec.DeepCopy(),
	}
	// Reconcile may run several times for a job, so the copy may exist
	return ctrl.Result{}, client.IgnoreAlreadyExists(r.Create(ctx, retry))
}
```

Agents of the new job see the new name in `MUTO_JOB_ID`.

### Pattern 3: Defaults for New Tenants

Muto creates a tenant's namespace, but no quotas. This one watches `Tenant` resources and adds a `ResourceQuota`. It needs `get`, `list` and `watch` on `tenants`, and `create` on `resourcequotas`. Because the type isn't one of Muto's, `main` also has to call `corev1.AddToScheme(scheme)`:

```go
func (r *TenantQuotaReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	tenant := &v1alpha1.Tenant{}
	if err := r.Get(ctx, req.NamespacedName, tenant); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// Ready means that the namespace exists
	if !tenant.Status.Ready || !tenant.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	quota := &corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "tenant-quota",
			Namespace: tenant.Spec.Namespace,
		},
		Spec: corev1.ResourceQuotaSpec{
			Hard: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("50")},
		},
	}
	return ctrl.Result{}, client.IgnoreAlreadyExists(r.Create(ctx, quota))
}

func (r *TenantQuotaReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("tenant-quota").
		For(&v1alpha1.Tenant{}).
		Complete(r)
}
```

### What a Reconciler Can't Change

Changing `spec.agents` of a job that is `Running` has no effect, so a reconciler can't scale it. Leave `status` to the Muto operator, which uses it to track the job's agents. To influence what runs, create and delete jobs.

## Testing Custom Reconcilers

controller-runtime has a fake client, so a test needs no cluster:

```go
// cmd/job-monitor/reconciler_test.go
package main

import (
	"context"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/muto-io/muto/platform/k8s/types/v1alpha1"
)

func TestJobMonitorReconciler(t *testing.T) {
	tests := []struct {
		name       string
		runningFor time.Duration
		wantEvent  bool
	}{
		{"within the limit", 1 * time.Minute, false},
		{"over the limit", 3 * time.Minute, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme := runtime.NewScheme()
			if err := v1alpha1.AddToScheme(scheme); err != nil {
				t.Fatal(err)
			}
			if err := addPolicyToScheme(scheme); err != nil {
				t.Fatal(err)
			}

			startedAt := metav1.NewTime(time.Now().Add(-tt.runningFor))
			job := &v1alpha1.AgentJob{
				ObjectMeta: metav1.ObjectMeta{Name: "test-job", Namespace: "tenant-a", UID: "1"},
				Status:     v1alpha1.AgentJobStatus{Phase: "Running", StartedAt: &startedAt},
			}
			policy := &JobMonitoringPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: policyName, Namespace: "tenant-a"},
				Spec:       JobMonitoringPolicySpec{MaxDurationMinutes: 2},
			}
			recorder := events.NewFakeRecorder(10)
			r := &JobMonitorReconciler{
				Client:   fake.NewClientBuilder().WithScheme(scheme).WithObjects(job, policy).Build(),
				Recorder: recorder,
			}

			// The second call must not alert again
			var result ctrl.Result
			for range 2 {
				var err error
				result, err = r.Reconcile(context.Background(),
					ctrl.Request{NamespacedName: client.ObjectKeyFromObject(job)})
				if err != nil {
					t.Fatal(err)
				}
			}

			wantEvents := 0
			if tt.wantEvent {
				wantEvents = 1
			}
			if got := len(recorder.Events); got != wantEvents {
				t.Errorf("got %d events, want %d", got, wantEvents)
			}
			if gotRequeue := result.RequeueAfter > 0; gotRequeue == tt.wantEvent {
				t.Errorf("RequeueAfter = %s", result.RequeueAfter)
			}
		})
	}
}
```

```bash
go test ./cmd/job-monitor
```

## Debugging Custom Reconcilers

### Watch Reconciler Logs

The program logs to its terminal, or to the log of its Pod. controller-runtime logs each error that `Reconcile` returns, with the name and namespace of the resource. For more detail, create the logger with `zap.New(zap.UseDevMode(true))`, which also shows `log.V(1)` messages.

### Inspect Reconciler State

```bash
# List the policies
kubectl get jobmonitoringpolicies -A

# Events on a job
kubectl describe agentjob long-running-job -n tenant-a

# Metrics, labelled with the name given to Named()
curl -s http://localhost:8082/metrics | grep 'controller="job-monitor"'
```

### Common Issues

**Issue**: The program stops with `no matches for kind "JobMonitoringPolicy"`

The CRD isn't installed:

```bash
kubectl get crd jobmonitoringpolicies.example.com
```

**Issue**: Reconciler runs in the cluster but doesn't take action

Its log shows `forbidden` errors if permissions are missing. Check them:

```bash
kubectl auth can-i list agentjobs.muto.io -A \
  --as=system:serviceaccount:muto-system:job-monitor
```

**Issue**: High CPU usage from reconciler

Return a longer `RequeueAfter`, and filter out events you don't need. This one ignores updates that change neither the spec nor the labels, so don't use it in a reconciler that reacts to the status:

```go
For(&v1alpha1.Tenant{}, builder.WithPredicates(predicate.Or(
	predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{})))
```

## Next Steps

- **[Scheduling Agent Jobs](../scheduling-agent-jobs.md)** - Job configuration
- **[CRD Type Reference](../../api-reference/crd-types.md)** - Fields and status of Muto's resources
- **[Architecture: Reconcilers](../../architecture/reconcilers.md)** - How reconcilers work
- **[Development Setup](../../development/setup.md)** - Set up dev environment
- **[Monitoring](../../operations/monitoring-observability.md)** - Metrics and logs of the Muto operator

---
