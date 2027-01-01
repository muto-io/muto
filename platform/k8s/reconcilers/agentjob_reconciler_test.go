package reconcilers_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/muto-io/muto/core/agent"
	"github.com/muto-io/muto/platform/k8s/metrics"
	"github.com/muto-io/muto/platform/k8s/reconcilers"
	v1alpha1 "github.com/muto-io/muto/platform/k8s/types/v1alpha1"
	"github.com/prometheus/client_golang/prometheus/testutil"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	k8sadapter "github.com/muto-io/muto/platform/k8s"
)

// fakeAdapter is an in-memory scheduler.PlatformAdapter with no platform
// dependency at all (no Pods, no CF). It exists to prove that
// AgentJobReconciler no longer requires Kubernetes Pods to function.
type fakeAdapter struct {
	mu         sync.Mutex
	nextID     int
	states     map[string]agent.EventType // terminal state per agent ID; absent = still running
	terminated []string
	failSpawn  int   // 1-based SpawnAgent call that fails once; 0 = never
	spawnErr   error // error of that failure; nil = a generic one
	statusErr  map[string]error
	polls      map[string]int  // AgentStatus calls per agent ID
	specs      []agent.Spec    // every SpawnAgent call
	foreign    map[string]bool // IDs that belong to nobody's job here
}

func newFakeAdapter() *fakeAdapter {
	return &fakeAdapter{
		states:    make(map[string]agent.EventType),
		statusErr: make(map[string]error),
		polls:     make(map[string]int),
	}
}

func (f *fakeAdapter) SpawnAgent(_ context.Context, spec *agent.Spec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	f.specs = append(f.specs, *spec)
	if f.nextID == f.failSpawn {
		if f.spawnErr != nil {
			return "", f.spawnErr
		}
		return "", fmt.Errorf("injected spawn failure")
	}
	return fmt.Sprintf("fake-%d-%s", f.nextID, spec.Name), nil
}

func (f *fakeAdapter) TerminateAgent(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.terminated = append(f.terminated, id)
	return nil
}

func (f *fakeAdapter) WatchAgent(_ context.Context, _ string) (<-chan agent.Event, error) {
	ch := make(chan agent.Event)
	close(ch)
	return ch, nil
}

func (f *fakeAdapter) AgentStatus(_ context.Context, id string) (*agent.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.polls[id]++
	if err := f.statusErr[id]; err != nil {
		return nil, err
	}
	state, ok := f.states[id]
	if !ok {
		return nil, nil
	}
	return &agent.Event{AgentID: id, Type: state}, nil
}

func (f *fakeAdapter) OwnsAgent(_ context.Context, id string, _ agent.Owner) (bool, error) {
	return !f.foreign[id], nil
}

func (f *fakeAdapter) complete(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.states[id] = agent.EventCompleted
}

func TestAgentJobReconcilerUsesAdapterNotPods(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	tenant := &v1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: "fake-tenant"},
		Spec: v1alpha1.TenantSpec{
			Namespace:  "fake-ns",
			MessageBus: v1alpha1.TenantBusSpec{Type: "nats"},
		},
	}
	job := &v1alpha1.AgentJob{
		ObjectMeta: metav1.ObjectMeta{Name: "fake-job", Namespace: "fake-ns"},
		Spec: v1alpha1.AgentJobSpec{
			TenantRef: "fake-tenant",
			Agents:    []v1alpha1.AgentRoleSpec{{Role: "worker", Command: "run.sh", MaxReplicas: 2}},
		},
	}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant, job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()

	adapter := newFakeAdapter()
	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: adapter}
	ctx := context.Background()
	req := ctrl.Request{NamespacedName: types.NamespacedName{Name: "fake-job", Namespace: "fake-ns"}}

	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}

	updated := &v1alpha1.AgentJob{}
	if err := fakeClient.Get(ctx, types.NamespacedName{Name: "fake-job", Namespace: "fake-ns"}, updated); err != nil {
		t.Fatal(err)
	}
	if updated.Status.Phase != "Running" {
		t.Fatalf("expected Running, got %q", updated.Status.Phase)
	}
	if len(updated.Status.AgentIDs) != 2 {
		t.Fatalf("expected 2 agent IDs for MaxReplicas=2, got %d", len(updated.Status.AgentIDs))
	}

	podList := &corev1.PodList{}
	if err := fakeClient.List(ctx, podList); err != nil {
		t.Fatal(err)
	}
	if len(podList.Items) != 0 {
		t.Errorf("expected no Pods created via a non-K8s adapter, got %d", len(podList.Items))
	}

	for _, id := range updated.Status.AgentIDs {
		adapter.complete(id)
	}
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	if err := fakeClient.Get(ctx, types.NamespacedName{Name: "fake-job", Namespace: "fake-ns"}, updated); err != nil {
		t.Fatal(err)
	}
	if updated.Status.Phase != "Succeeded" {
		t.Fatalf("expected Succeeded, got %q", updated.Status.Phase)
	}

	updated.Status.Phase = "Terminating"
	if err := fakeClient.Status().Update(ctx, updated); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	if len(adapter.terminated) != 2 {
		t.Fatalf("expected TerminateAgent called for 2 agents, got %d", len(adapter.terminated))
	}
}

func TestAgentJobReconcilerPendingToRunning(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	tenant := &v1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: "acme"},
		Spec: v1alpha1.TenantSpec{
			Namespace:  "acme-agents",
			MessageBus: v1alpha1.TenantBusSpec{Type: "nats"},
		},
	}
	job := &v1alpha1.AgentJob{
		ObjectMeta: metav1.ObjectMeta{Name: "job-1", Namespace: "acme-agents"},
		Spec: v1alpha1.AgentJobSpec{
			TenantRef:  "acme",
			Agents:     []v1alpha1.AgentRoleSpec{{Role: "worker", Image: "img:1", MaxReplicas: 1}},
			MessageBus: v1alpha1.JobBusSpec{Topic: "job-1-topic"},
		},
	}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant, job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()

	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: k8sadapter.NewK8sAdapter(fakeClient, "acme-agents")}
	_, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "job-1", Namespace: "acme-agents"},
	})
	if err != nil {
		t.Fatal(err)
	}

	updated := &v1alpha1.AgentJob{}
	_ = fakeClient.Get(context.Background(), types.NamespacedName{Name: "job-1", Namespace: "acme-agents"}, updated)
	if updated.Status.Phase != "Running" {
		t.Errorf("expected Running, got %q", updated.Status.Phase)
	}

	podList := &corev1.PodList{}
	if err := fakeClient.List(context.Background(), podList, client.InNamespace("acme-agents")); err != nil {
		t.Fatal(err)
	}
	if len(podList.Items) != 1 {
		t.Fatalf("expected 1 pod, got %d", len(podList.Items))
	}
	envMap := map[string]string{}
	for _, e := range podList.Items[0].Spec.Containers[0].Env {
		envMap[e.Name] = e.Value
	}
	if envMap["MUTO_JOB_ID"] != "job-1" {
		t.Errorf("expected MUTO_JOB_ID=job-1 on job pod, got %q", envMap["MUTO_JOB_ID"])
	}
	if envMap["MUTO_MESSAGEBUS_TOPIC"] != "job-1-topic" {
		t.Errorf("expected MUTO_MESSAGEBUS_TOPIC=job-1-topic on job pod, got %q", envMap["MUTO_MESSAGEBUS_TOPIC"])
	}
}

func TestAgentJobReconcilerInjectsA2AEnvVars(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	tenant := &v1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: "a2a-tenant"},
		Spec: v1alpha1.TenantSpec{
			Namespace:     "a2a-ns",
			IsolationTier: "dedicated",
			MessageBus:    v1alpha1.TenantBusSpec{Type: "a2a", Dedicated: true},
		},
	}
	job := &v1alpha1.AgentJob{
		ObjectMeta: metav1.ObjectMeta{Name: "job-a2a", Namespace: "a2a-ns"},
		Spec: v1alpha1.AgentJobSpec{
			TenantRef: "a2a-tenant",
			Agents:    []v1alpha1.AgentRoleSpec{{Role: "worker", Image: "img:1", MaxReplicas: 1}},
		},
	}

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(tenant, job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()

	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: k8sadapter.NewK8sAdapter(fakeClient, "a2a-ns")}
	_, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "job-a2a", Namespace: "a2a-ns"},
	})
	if err != nil {
		t.Fatal(err)
	}

	podList := &corev1.PodList{}
	_ = fakeClient.List(context.Background(), podList, client.InNamespace("a2a-ns"))
	if len(podList.Items) == 0 {
		t.Fatal("expected pod to be created")
	}
	pod := podList.Items[0]

	envMap := map[string]string{}
	secretRefMap := map[string]*corev1.SecretKeySelector{}
	for _, e := range pod.Spec.Containers[0].Env {
		if e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
			secretRefMap[e.Name] = e.ValueFrom.SecretKeyRef
		} else {
			envMap[e.Name] = e.Value
		}
	}
	if envMap["MUTO_A2A_GATEWAY"] != "http://a2a-gateway.a2a-ns.svc.cluster.local:8080" {
		t.Errorf("unexpected MUTO_A2A_GATEWAY: %q", envMap["MUTO_A2A_GATEWAY"])
	}
	ref := secretRefMap["MUTO_A2A_TOKEN"]
	if ref == nil {
		t.Fatal("expected MUTO_A2A_TOKEN to use valueFrom.secretKeyRef, got plain value")
	}
	if ref.Name != "muto-a2a-token" || ref.Key != "token" {
		t.Errorf("unexpected secretKeyRef for MUTO_A2A_TOKEN: name=%q key=%q", ref.Name, ref.Key)
	}
}

func TestAgentJobReconcilerNoA2AEnvVarsForNATSTenant(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	tenant := &v1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: "nats-tenant"},
		Spec: v1alpha1.TenantSpec{
			Namespace:  "nats-ns",
			MessageBus: v1alpha1.TenantBusSpec{Type: "nats"},
		},
	}
	job := &v1alpha1.AgentJob{
		ObjectMeta: metav1.ObjectMeta{Name: "job-nats", Namespace: "nats-ns"},
		Spec: v1alpha1.AgentJobSpec{
			TenantRef: "nats-tenant",
			Agents:    []v1alpha1.AgentRoleSpec{{Role: "worker", Image: "img:1", MaxReplicas: 1}},
		},
	}

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(tenant, job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()

	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: k8sadapter.NewK8sAdapter(fakeClient, "nats-ns")}
	_, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "job-nats", Namespace: "nats-ns"},
	})
	if err != nil {
		t.Fatal(err)
	}

	podList := &corev1.PodList{}
	_ = fakeClient.List(context.Background(), podList, client.InNamespace("nats-ns"))
	if len(podList.Items) == 0 {
		t.Fatal("expected pod to be created")
	}
	pod := podList.Items[0]

	for _, e := range pod.Spec.Containers[0].Env {
		if e.Name == "MUTO_A2A_GATEWAY" || e.Name == "MUTO_A2A_TOKEN" {
			t.Errorf("unexpected env var %q in non-A2A tenant pod", e.Name)
		}
	}
}

func TestAgentJobReconcilerRecordsMetricsOnCompletion(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	tenant := &v1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: "metrics-job-tenant"},
		Spec: v1alpha1.TenantSpec{
			Namespace:  "metrics-job-agents",
			MessageBus: v1alpha1.TenantBusSpec{Type: "nats"},
		},
	}
	job := &v1alpha1.AgentJob{
		ObjectMeta: metav1.ObjectMeta{Name: "metrics-job", Namespace: "metrics-job-agents"},
		Spec: v1alpha1.AgentJobSpec{
			TenantRef: "metrics-job-tenant",
			Agents:    []v1alpha1.AgentRoleSpec{{Role: "worker", Image: "img:1", MaxReplicas: 1}},
		},
	}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant, job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()
	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: k8sadapter.NewK8sAdapter(fakeClient, "metrics-job-agents")}
	ctx := context.Background()
	req := ctrl.Request{NamespacedName: types.NamespacedName{Name: "metrics-job", Namespace: "metrics-job-agents"}}

	// Pending -> Running: creates the pod and should record JobStarted.
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	if got := testutil.ToFloat64(metrics.AgentsRunning.WithLabelValues("metrics-job-tenant")); got != 1 {
		t.Errorf("AgentsRunning{metrics-job-tenant} = %v, want 1 after pod creation", got)
	}

	// Mark the pod Succeeded so the next reconcile sees the job as done.
	podList := &corev1.PodList{}
	if err := fakeClient.List(ctx, podList, client.InNamespace("metrics-job-agents")); err != nil {
		t.Fatal(err)
	}
	if len(podList.Items) != 1 {
		t.Fatalf("expected 1 pod, got %d", len(podList.Items))
	}
	pod := podList.Items[0]
	pod.Status.Phase = corev1.PodSucceeded
	if err := fakeClient.Status().Update(ctx, &pod); err != nil {
		t.Fatal(err)
	}

	jobsTotalBefore := testutil.ToFloat64(metrics.JobsTotal.WithLabelValues("metrics-job-tenant", "succeeded"))

	// Running -> Succeeded: should record JobFinished.
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}

	if got := testutil.ToFloat64(metrics.JobsTotal.WithLabelValues("metrics-job-tenant", "succeeded")); got != jobsTotalBefore+1 {
		t.Errorf("JobsTotal{metrics-job-tenant,succeeded} = %v, want %v", got, jobsTotalBefore+1)
	}
	if got := testutil.ToFloat64(metrics.AgentsRunning.WithLabelValues("metrics-job-tenant")); got != 0 {
		t.Errorf("AgentsRunning{metrics-job-tenant} = %v, want 0 after completion", got)
	}
}

func TestAgentJobReconcilerRecordsFailedJobMetrics(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	tenant := &v1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: "failed-job-tenant"},
		Spec: v1alpha1.TenantSpec{
			Namespace:  "failed-job-agents",
			MessageBus: v1alpha1.TenantBusSpec{Type: "nats"},
		},
	}
	job := &v1alpha1.AgentJob{
		ObjectMeta: metav1.ObjectMeta{Name: "failed-job", Namespace: "failed-job-agents"},
		Spec: v1alpha1.AgentJobSpec{
			TenantRef: "failed-job-tenant",
			Agents:    []v1alpha1.AgentRoleSpec{{Role: "worker", Image: "img:1", MaxReplicas: 1}},
		},
	}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant, job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()
	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: k8sadapter.NewK8sAdapter(fakeClient, "failed-job-agents")}
	ctx := context.Background()
	req := ctrl.Request{NamespacedName: types.NamespacedName{Name: "failed-job", Namespace: "failed-job-agents"}}

	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}

	podList := &corev1.PodList{}
	if err := fakeClient.List(ctx, podList, client.InNamespace("failed-job-agents")); err != nil {
		t.Fatal(err)
	}
	if len(podList.Items) != 1 {
		t.Fatalf("expected 1 pod, got %d", len(podList.Items))
	}
	pod := podList.Items[0]
	pod.Status.Phase = corev1.PodFailed
	if err := fakeClient.Status().Update(ctx, &pod); err != nil {
		t.Fatal(err)
	}

	before := testutil.ToFloat64(metrics.JobsTotal.WithLabelValues("failed-job-tenant", "failed"))

	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}

	if got := testutil.ToFloat64(metrics.JobsTotal.WithLabelValues("failed-job-tenant", "failed")); got != before+1 {
		t.Errorf("JobsTotal{failed-job-tenant,failed} = %v, want %v", got, before+1)
	}
}

func TestAgentJobReconcilerDoesNotDoubleCountOnStatusUpdateFailure(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	tenant := &v1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: "retry-tenant"},
		Spec: v1alpha1.TenantSpec{
			Namespace:  "retry-agents",
			MessageBus: v1alpha1.TenantBusSpec{Type: "nats"},
		},
	}
	job := &v1alpha1.AgentJob{
		ObjectMeta: metav1.ObjectMeta{Name: "retry-job", Namespace: "retry-agents"},
		Spec: v1alpha1.AgentJobSpec{
			TenantRef: "retry-tenant",
			Agents:    []v1alpha1.AgentRoleSpec{{Role: "worker", Image: "img:1", MaxReplicas: 1}},
		},
	}

	// Fail the write that follows the spawn, not the claim that precedes it.
	failNextUpdate := true
	baseClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant, job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()
	fakeClient := interceptor.NewClient(baseClient, interceptor.Funcs{
		SubResourceUpdate: func(ctx context.Context, c client.Client, subResourceName string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
			if failNextUpdate && obj.(*v1alpha1.AgentJob).Status.Phase == "Running" {
				failNextUpdate = false
				return fmt.Errorf("injected failure")
			}
			return c.Status().Update(ctx, obj, opts...)
		},
	})

	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: k8sadapter.NewK8sAdapter(fakeClient, "retry-agents")}
	ctx := context.Background()
	req := ctrl.Request{NamespacedName: types.NamespacedName{Name: "retry-job", Namespace: "retry-agents"}}

	before := testutil.ToFloat64(metrics.AgentsRunning.WithLabelValues("retry-tenant"))

	// First reconcile: Status().Update fails, so JobStarted must NOT fire.
	if _, err := r.Reconcile(ctx, req); err == nil {
		t.Fatal("expected an error from the injected Status().Update failure")
	}
	if got := testutil.ToFloat64(metrics.AgentsRunning.WithLabelValues("retry-tenant")); got != before {
		t.Errorf("AgentsRunning{retry-tenant} = %v after failed update, want unchanged %v", got, before)
	}

	// Second reconcile: succeeds, JobStarted fires exactly once.
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	if got := testutil.ToFloat64(metrics.AgentsRunning.WithLabelValues("retry-tenant")); got != before+1 {
		t.Errorf("AgentsRunning{retry-tenant} = %v after retry, want %v", got, before+1)
	}
}

func TestAgentJobReconcilerAddsFinalizerOnCreate(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	tenant := &v1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: "finalizer-tenant"},
		Spec: v1alpha1.TenantSpec{
			Namespace:  "finalizer-tenant-ns",
			MessageBus: v1alpha1.TenantBusSpec{Type: "nats"},
		},
	}
	job := &v1alpha1.AgentJob{
		ObjectMeta: metav1.ObjectMeta{Name: "finalizer-job", Namespace: "finalizer-tenant-ns"},
		Spec: v1alpha1.AgentJobSpec{
			TenantRef: "finalizer-tenant",
			Agents:    []v1alpha1.AgentRoleSpec{{Role: "worker", Image: "img:1", MaxReplicas: 1}},
		},
	}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant, job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()
	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: k8sadapter.NewK8sAdapter(fakeClient, "finalizer-tenant-ns")}

	_, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "finalizer-job", Namespace: "finalizer-tenant-ns"},
	})
	if err != nil {
		t.Fatal(err)
	}

	got := &v1alpha1.AgentJob{}
	if err := fakeClient.Get(context.Background(), types.NamespacedName{Name: "finalizer-job", Namespace: "finalizer-tenant-ns"}, got); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range got.Finalizers {
		if f == "muto.io/agentjob-cleanup" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected muto.io/agentjob-cleanup finalizer to be added, got finalizers: %v", got.Finalizers)
	}
}

func TestAgentJobReconcilerDeletionTerminatesAgentsAndRemovesFinalizer(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	job := &v1alpha1.AgentJob{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "deleting-job",
			Namespace:  "deleting-ns",
			Finalizers: []string{"muto.io/agentjob-cleanup"},
		},
		Spec: v1alpha1.AgentJobSpec{
			TenantRef: "deleting-tenant",
			Agents:    []v1alpha1.AgentRoleSpec{{Role: "worker", Image: "img:1", MaxReplicas: 2}},
		},
		Status: v1alpha1.AgentJobStatus{
			Phase:    "Running",
			AgentIDs: []string{"deleting-ns/agent-0", "deleting-ns/agent-1"},
		},
	}

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()

	adapter := newFakeAdapter()
	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: adapter}

	// Mark the AgentJob for deletion directly (not via the TTL->Terminating
	// path). Because the finalizer is present, the fake client (like a real
	// API server) keeps the object around with a DeletionTimestamp set
	// instead of deleting it outright.
	if err := fakeClient.Delete(context.Background(), job); err != nil {
		t.Fatal(err)
	}

	if _, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "deleting-job", Namespace: "deleting-ns"},
	}); err != nil {
		t.Fatal(err)
	}

	if len(adapter.terminated) != 2 {
		t.Fatalf("expected TerminateAgent called for 2 tracked agents, got %d: %v", len(adapter.terminated), adapter.terminated)
	}

	// Finalizer removed -> AgentJob object itself is now gone.
	remaining := &v1alpha1.AgentJob{}
	err := fakeClient.Get(context.Background(), types.NamespacedName{Name: "deleting-job", Namespace: "deleting-ns"}, remaining)
	if err == nil {
		t.Errorf("expected AgentJob to be fully deleted once finalizer is removed, got finalizers: %v", remaining.Finalizers)
	}
}

func TestAgentJobReconcilerTerminatingDeletesWithoutDoubleTerminate(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	job := &v1alpha1.AgentJob{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "ttl-job",
			Namespace:  "ttl-ns",
			Finalizers: []string{"muto.io/agentjob-cleanup"},
		},
		Spec: v1alpha1.AgentJobSpec{
			TenantRef: "ttl-tenant",
			Agents:    []v1alpha1.AgentRoleSpec{{Role: "worker", Image: "img:1", MaxReplicas: 2}},
		},
		Status: v1alpha1.AgentJobStatus{
			Phase:    "Terminating",
			AgentIDs: []string{"ttl-ns/agent-0", "ttl-ns/agent-1"},
		},
	}

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()

	adapter := newFakeAdapter()
	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: adapter}

	// The job is already in the TTL-driven Terminating phase (not a direct
	// delete), with the finalizer already present as every reconciled
	// AgentJob now carries it. A single reconcile must terminate each
	// tracked agent exactly once and fully delete the object - not merely
	// set a DeletionTimestamp that would bounce back through
	// finalizeAgentJob and terminate everything a second time.
	if _, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "ttl-job", Namespace: "ttl-ns"},
	}); err != nil {
		t.Fatal(err)
	}

	if len(adapter.terminated) != 2 {
		t.Fatalf("expected TerminateAgent called exactly once per tracked agent (2), got %d: %v", len(adapter.terminated), adapter.terminated)
	}

	remaining := &v1alpha1.AgentJob{}
	err := fakeClient.Get(context.Background(), types.NamespacedName{Name: "ttl-job", Namespace: "ttl-ns"}, remaining)
	if !errors.IsNotFound(err) {
		t.Fatalf("expected AgentJob to be fully deleted in one pass, got err=%v remaining=%+v", err, remaining)
	}
}

func TestAgentJobReconcilerRunningWithNoTrackedAgentIDsRequeuesWithoutSucceeding(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	job := &v1alpha1.AgentJob{
		ObjectMeta: metav1.ObjectMeta{Name: "untracked-job", Namespace: "untracked-ns", Finalizers: []string{"muto.io/agentjob-cleanup"}},
		Spec: v1alpha1.AgentJobSpec{
			TenantRef: "untracked-tenant",
			Agents:    []v1alpha1.AgentRoleSpec{{Role: "worker", Image: "img:1", MaxReplicas: 1}},
		},
		Status: v1alpha1.AgentJobStatus{
			Phase:    "Running",
			AgentIDs: nil,
		},
	}

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()

	adapter := newFakeAdapter()
	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: adapter}

	result, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "untracked-job", Namespace: "untracked-ns"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.RequeueAfter != 5*time.Second {
		t.Errorf("expected RequeueAfter=5s, got %v", result.RequeueAfter)
	}

	updated := &v1alpha1.AgentJob{}
	if err := fakeClient.Get(context.Background(), types.NamespacedName{Name: "untracked-job", Namespace: "untracked-ns"}, updated); err != nil {
		t.Fatal(err)
	}
	if updated.Status.Phase != "Running" {
		t.Errorf("expected job to remain Running with untracked AgentIDs, got %q", updated.Status.Phase)
	}
}

// pendingFixture returns a two-replica job and its tenant for the spawn tests.
func pendingFixture(jobNamespace string) (*v1alpha1.Tenant, *v1alpha1.AgentJob, *runtime.Scheme) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	tenant := &v1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: "spawn-tenant"},
		Spec:       v1alpha1.TenantSpec{Namespace: "spawn-ns"},
	}
	job := &v1alpha1.AgentJob{
		ObjectMeta: metav1.ObjectMeta{Name: "spawn-job", Namespace: jobNamespace},
		Spec: v1alpha1.AgentJobSpec{
			TenantRef: "spawn-tenant",
			Agents:    []v1alpha1.AgentRoleSpec{{Role: "worker", Image: "img:1", MaxReplicas: 2}},
		},
	}
	return tenant, job, scheme
}

func TestAgentJobReconcilerTracksAgentsOnPartialSpawnFailure(t *testing.T) {
	tenant, job, scheme := pendingFixture("spawn-ns")
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant, job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()
	adapter := newFakeAdapter()
	adapter.failSpawn = 2
	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: adapter}
	ctx := context.Background()
	key := types.NamespacedName{Name: "spawn-job", Namespace: "spawn-ns"}

	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err == nil {
		t.Fatal("expected the injected spawn failure")
	}
	got := &v1alpha1.AgentJob{}
	if err := fakeClient.Get(ctx, key, got); err != nil {
		t.Fatal(err)
	}
	if len(got.Status.AgentIDs) != 1 || got.Status.Phase != "Pending" {
		t.Fatalf("expected the spawned agent tracked on a Pending job, got %q %v", got.Status.Phase, got.Status.AgentIDs)
	}
	first := got.Status.AgentIDs[0]

	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	if err := fakeClient.Get(ctx, key, got); err != nil {
		t.Fatal(err)
	}
	if len(got.Status.AgentIDs) != 2 || got.Status.AgentIDs[0] != first || adapter.nextID != 3 {
		t.Fatalf("expected the first agent reused and one more spawned, got %v after %d calls", got.Status.AgentIDs, adapter.nextID)
	}
}

func TestAgentJobReconcilerStaleReadDoesNotSpawn(t *testing.T) {
	tenant, job, scheme := pendingFixture("spawn-ns")
	baseClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant, job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()
	var stale *v1alpha1.AgentJob
	fakeClient := interceptor.NewClient(baseClient, interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if j, ok := obj.(*v1alpha1.AgentJob); ok && stale != nil {
				stale.DeepCopyInto(j)
				return nil
			}
			return c.Get(ctx, key, obj, opts...)
		},
	})
	adapter := newFakeAdapter()
	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: adapter}
	ctx := context.Background()
	key := types.NamespacedName{Name: "spawn-job", Namespace: "spawn-ns"}

	before := &v1alpha1.AgentJob{}
	if err := baseClient.Get(ctx, key, before); err != nil {
		t.Fatal(err)
	}
	before.Finalizers = []string{"muto.io/agentjob-cleanup"}
	if err := baseClient.Update(ctx, before); err != nil {
		t.Fatal(err)
	}
	cached := before.DeepCopy()

	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	stale = cached // the informer has not caught up with the status writes
	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); !errors.IsConflict(err) {
		t.Fatalf("expected a conflict from the stale read, got %v", err)
	}
	if adapter.nextID != 2 {
		t.Fatalf("expected 2 SpawnAgent calls in total, got %d", adapter.nextID)
	}
}

func TestAgentJobReconcilerRejectsJobOutsideTenantNamespace(t *testing.T) {
	tenant, job, scheme := pendingFixture("other-ns")
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant, job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()
	adapter := newFakeAdapter()
	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: adapter}

	_, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "spawn-job", Namespace: "other-ns"},
	})
	if err == nil || adapter.nextID != 0 {
		t.Fatalf("expected an error and no spawn, got err=%v spawns=%d", err, adapter.nextID)
	}
}

func TestAgentJobReconcilerNeverTerminatesOutsideJobNamespace(t *testing.T) {
	_, job, scheme := pendingFixture("spawn-ns")
	job.Finalizers = []string{"muto.io/agentjob-cleanup"}
	job.Status = v1alpha1.AgentJobStatus{Phase: "Terminating", AgentIDs: []string{"kube-system/coredns", "spawn-ns/agent-0"}}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()
	adapter := newFakeAdapter()
	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: adapter}

	if _, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "spawn-job", Namespace: "spawn-ns"},
	}); err != nil {
		t.Fatal(err)
	}
	if len(adapter.terminated) != 1 || adapter.terminated[0] != "spawn-ns/agent-0" {
		t.Fatalf("expected only the in-namespace agent terminated, got %v", adapter.terminated)
	}
}

func TestAgentJobReconcilerAdoptsPreUpgradePods(t *testing.T) {
	_, job, scheme := pendingFixture("spawn-ns")
	job.UID = "job-uid"
	job.Status = v1alpha1.AgentJobStatus{Phase: "Running", ActiveAgents: 1}
	labels := map[string]string{"muto.io/job": "spawn-job"}
	owned := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name: "spawn-job-worker", Namespace: "spawn-ns", Labels: labels,
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(job, v1alpha1.GroupVersion.WithKind("AgentJob"))},
	}}
	unowned := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "someone-else", Namespace: "spawn-ns", Labels: labels}}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(job, owned, unowned).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()
	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: newFakeAdapter()}
	ctx := context.Background()
	key := types.NamespacedName{Name: "spawn-job", Namespace: "spawn-ns"}

	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	got := &v1alpha1.AgentJob{}
	if err := fakeClient.Get(ctx, key, got); err != nil {
		t.Fatal(err)
	}
	if len(got.Status.AgentIDs) != 1 || got.Status.AgentIDs[0] != "spawn-ns/spawn-job-worker" {
		t.Fatalf("expected only the owned pod adopted, got %v", got.Status.AgentIDs)
	}
}

func TestAgentJobReconcilerMatchesSavedAgentsByRoleOnRetry(t *testing.T) {
	a := v1alpha1.AgentRoleSpec{Role: "a", Image: "img:1"}
	b := v1alpha1.AgentRoleSpec{Role: "b", Image: "img:1"}
	for name, tc := range map[string]struct {
		edited     []v1alpha1.AgentRoleSpec
		wantRoles  []string
		terminated int
	}{
		"reordered": {edited: []v1alpha1.AgentRoleSpec{b, a}, wantRoles: []string{"b", "a"}},
		"removed":   {edited: []v1alpha1.AgentRoleSpec{b}, wantRoles: []string{"b"}, terminated: 1},
	} {
		t.Run(name, func(t *testing.T) {
			tenant, job, scheme := pendingFixture("spawn-ns")
			job.Spec.Agents = []v1alpha1.AgentRoleSpec{a, b}
			fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant, job).
				WithStatusSubresource(&v1alpha1.AgentJob{}).Build()
			adapter := newFakeAdapter()
			adapter.failSpawn = 2
			r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: adapter}
			ctx := context.Background()
			key := types.NamespacedName{Name: "spawn-job", Namespace: "spawn-ns"}

			if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err == nil {
				t.Fatal("expected the injected spawn failure")
			}
			got := &v1alpha1.AgentJob{}
			if err := fakeClient.Get(ctx, key, got); err != nil {
				t.Fatal(err)
			}
			saved := got.Status.AgentIDs[0] // role "a"
			got.Spec.Agents = tc.edited
			if err := fakeClient.Update(ctx, got); err != nil {
				t.Fatal(err)
			}

			if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil {
				t.Fatal(err)
			}
			if err := fakeClient.Get(ctx, key, got); err != nil {
				t.Fatal(err)
			}
			if len(got.Status.AgentIDs) != len(tc.wantRoles) {
				t.Fatalf("want agents for %v, got %v", tc.wantRoles, got.Status.AgentIDs)
			}
			for i, role := range tc.wantRoles {
				if id := got.Status.AgentIDs[i]; !strings.HasSuffix(id, "spawn-job-"+role) {
					t.Fatalf("agent %d should have role %q, got %v", i, role, got.Status.AgentIDs)
				}
			}
			if tc.terminated == 0 && got.Status.AgentIDs[1] != saved {
				t.Fatalf("saved agent %q not reused: %v", saved, got.Status.AgentIDs)
			}
			if len(adapter.terminated) != tc.terminated || (tc.terminated == 1 && adapter.terminated[0] != saved) {
				t.Fatalf("unexpected terminations: %v", adapter.terminated)
			}
		})
	}
}

// runningTwoReplicas reconciles a two-replica job into Running.
func runningTwoReplicas(t *testing.T) (client.Client, *fakeAdapter, *reconcilers.AgentJobReconciler, types.NamespacedName, []string) {
	t.Helper()
	tenant, job, scheme := pendingFixture("spawn-ns")
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant, job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()
	adapter := newFakeAdapter()
	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: adapter}
	key := types.NamespacedName{Name: job.Name, Namespace: job.Namespace}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	got := &v1alpha1.AgentJob{}
	if err := fakeClient.Get(context.Background(), key, got); err != nil {
		t.Fatal(err)
	}
	if len(got.Status.AgentIDs) != 2 {
		t.Fatalf("expected 2 agents, got %v", got.Status.AgentIDs)
	}
	return fakeClient, adapter, r, key, got.Status.AgentIDs
}

func TestAgentJobReconcilerKeepsSeenSuccessAfterAgentDisappears(t *testing.T) {
	fakeClient, adapter, r, key, ids := runningTwoReplicas(t)
	ctx := context.Background()
	req := ctrl.Request{NamespacedName: key}

	adapter.complete(ids[0])
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	// A removed Pod is reported as failed.
	adapter.states[ids[0]] = agent.EventFailed
	adapter.complete(ids[1])
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}

	got := &v1alpha1.AgentJob{}
	if err := fakeClient.Get(ctx, key, got); err != nil {
		t.Fatal(err)
	}
	if got.Status.Phase != "Succeeded" {
		t.Errorf("phase = %q, want Succeeded", got.Status.Phase)
	}
	if adapter.polls[ids[0]] != 1 {
		t.Errorf("finished agent polled %d times, want 1", adapter.polls[ids[0]])
	}
}

func TestAgentJobReconcilerSavesResultsBeforeStatusError(t *testing.T) {
	fakeClient, adapter, r, key, ids := runningTwoReplicas(t)
	ctx := context.Background()

	adapter.complete(ids[0])
	adapter.statusErr[ids[1]] = fmt.Errorf("injected status failure")
	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err == nil {
		t.Fatal("expected the injected status failure")
	}

	got := &v1alpha1.AgentJob{}
	if err := fakeClient.Get(ctx, key, got); err != nil {
		t.Fatal(err)
	}
	if got.Status.AgentResults[ids[0]] != "Succeeded" {
		t.Errorf("AgentResults = %v, want %s Succeeded", got.Status.AgentResults, ids[0])
	}
}

func TestAgentJobReconcilerUnseenMissingAgentStillFails(t *testing.T) {
	fakeClient, adapter, r, key, ids := runningTwoReplicas(t)
	ctx := context.Background()

	adapter.states[ids[0]] = agent.EventFailed
	adapter.complete(ids[1])
	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}

	got := &v1alpha1.AgentJob{}
	if err := fakeClient.Get(ctx, key, got); err != nil {
		t.Fatal(err)
	}
	if got.Status.Phase != "Failed" {
		t.Errorf("phase = %q, want Failed", got.Status.Phase)
	}
}

// gaugeFixture uses a tenant per test, as the metrics are package-global.
func gaugeFixture(tenantName string) (*v1alpha1.Tenant, *v1alpha1.AgentJob, *runtime.Scheme, types.NamespacedName) {
	tenant, job, scheme := pendingFixture("spawn-ns")
	tenant.Name = tenantName
	job.Spec.TenantRef = tenantName
	return tenant, job, scheme, types.NamespacedName{Name: job.Name, Namespace: job.Namespace}
}

func assertGauges(t *testing.T, tenant string, agents, depth float64) {
	t.Helper()
	if got := testutil.ToFloat64(metrics.AgentsRunning.WithLabelValues(tenant)); got != agents {
		t.Errorf("AgentsRunning{%s} = %v, want %v", tenant, got, agents)
	}
	if got := testutil.ToFloat64(metrics.JobQueueDepth.WithLabelValues(tenant)); got != depth {
		t.Errorf("JobQueueDepth{%s} = %v, want %v", tenant, got, depth)
	}
}

func assertJobsTotal(t *testing.T, tenant string, succeeded, failed float64) {
	t.Helper()
	if got := testutil.ToFloat64(metrics.JobsTotal.WithLabelValues(tenant, "succeeded")); got != succeeded {
		t.Errorf("JobsTotal{%s,succeeded} = %v, want %v", tenant, got, succeeded)
	}
	if got := testutil.ToFloat64(metrics.JobsTotal.WithLabelValues(tenant, "failed")); got != failed {
		t.Errorf("JobsTotal{%s,failed} = %v, want %v", tenant, got, failed)
	}
}

func TestAgentJobReconcilerDeletingRunningJobLowersGauges(t *testing.T) {
	const name = "gauge-delete-tenant"
	tenant, job, scheme, key := gaugeFixture(name)
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant, job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()
	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: newFakeAdapter()}
	ctx := context.Background()
	req := ctrl.Request{NamespacedName: key}

	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	assertGauges(t, name, 2, 1)

	if err := fakeClient.Get(ctx, key, job); err != nil {
		t.Fatal(err)
	}
	if err := fakeClient.Delete(ctx, job); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}

	assertGauges(t, name, 0, 0)
	assertJobsTotal(t, name, 0, 0)
}

func TestAgentJobReconcilerDeleteConflictLowersGaugesOnce(t *testing.T) {
	const name = "gauge-conflict-tenant"
	tenant, job, scheme, key := gaugeFixture(name)
	base := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant, job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()
	failRemoval := true
	fakeClient := interceptor.NewClient(base, interceptor.Funcs{
		Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			if failRemoval && !obj.GetDeletionTimestamp().IsZero() {
				failRemoval = false
				return fmt.Errorf("injected conflict")
			}
			return c.Update(ctx, obj, opts...)
		},
	})
	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: newFakeAdapter()}
	ctx := context.Background()
	req := ctrl.Request{NamespacedName: key}

	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	if err := base.Get(ctx, key, job); err != nil {
		t.Fatal(err)
	}
	if err := base.Delete(ctx, job); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, req); err == nil {
		t.Fatal("expected the injected conflict")
	}
	assertGauges(t, name, 2, 1)
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}

	assertGauges(t, name, 0, 0)
}

func TestAgentJobReconcilerDeletingUnstartedOrFinishedJobKeepsGauges(t *testing.T) {
	for _, phase := range []string{"Pending", "Succeeded"} {
		t.Run(phase, func(t *testing.T) {
			name := "gauge-keep-" + strings.ToLower(phase)
			_, job, scheme, key := gaugeFixture(name)
			job.Finalizers = []string{"muto.io/agentjob-cleanup"}
			job.Status.Phase = phase
			fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(job).
				WithStatusSubresource(&v1alpha1.AgentJob{}).Build()
			r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: newFakeAdapter()}
			ctx := context.Background()

			if err := fakeClient.Delete(ctx, job); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil {
				t.Fatal(err)
			}

			assertGauges(t, name, 0, 0)
		})
	}
}

func TestAgentJobReconcilerEmptyAgentsFails(t *testing.T) {
	for _, phase := range []string{"", "Pending", "Running"} {
		t.Run("phase="+phase, func(t *testing.T) {
			name := "empty-agents-" + strings.ToLower(phase)
			tenant, job, scheme, key := gaugeFixture(name)
			job.Spec.Agents = []v1alpha1.AgentRoleSpec{}
			job.Status.Phase = phase
			fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant, job).
				WithStatusSubresource(&v1alpha1.AgentJob{}).Build()
			adapter := newFakeAdapter()
			r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: adapter}
			ctx := context.Background()

			if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil {
				t.Fatal(err)
			}
			got := &v1alpha1.AgentJob{}
			if err := fakeClient.Get(ctx, key, got); err != nil {
				t.Fatal(err)
			}

			if got.Status.Phase != "Failed" || got.Status.CompletedAt == nil {
				t.Errorf("expected Failed with CompletedAt, got %q %v", got.Status.Phase, got.Status.CompletedAt)
			}
			if adapter.nextID != 0 {
				t.Errorf("expected no spawn, got %d", adapter.nextID)
			}
			assertJobsTotal(t, name, 0, 1)
			assertGauges(t, name, 0, 0)
		})
	}
}

// spawnedSpecs reconciles pendingFixture's job once with the given roles and
// returns what the adapter was asked to spawn.
func spawnedSpecs(t *testing.T, roles []v1alpha1.AgentRoleSpec) []agent.Spec {
	t.Helper()
	tenant, job, scheme := pendingFixture("spawn-ns")
	job.UID = "uid-1"
	if roles != nil {
		job.Spec.Agents = roles
	}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant, job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()
	adapter := newFakeAdapter()
	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: adapter}
	key := types.NamespacedName{Name: "spawn-job", Namespace: "spawn-ns"}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	return adapter.specs
}

func specNames(specs []agent.Spec) []string {
	names := make([]string, len(specs))
	for i, s := range specs {
		names[i] = s.Name
	}
	return names
}

func TestAgentJobReconcilerPassesJobUID(t *testing.T) {
	specs := spawnedSpecs(t, nil)
	want := []string{"spawn-job-worker-0", "spawn-job-worker-1"}
	if got := specNames(specs); !slices.Equal(got, want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
	for _, s := range specs {
		if s.JobUID != "uid-1" {
			t.Errorf("%s: JobUID = %q", s.Name, s.JobUID)
		}
	}
}

func TestAgentJobReconcilerNamesRepeatedRolesUniquely(t *testing.T) {
	specs := spawnedSpecs(t, []v1alpha1.AgentRoleSpec{
		{Role: "worker", Image: "img:1"},
		{Role: "lead", Image: "img:1"},
		{Role: "worker", Image: "img:2", MaxReplicas: 2},
	})
	want := []string{"spawn-job-worker-0", "spawn-job-lead", "spawn-job-worker-1", "spawn-job-worker-2"}
	if got := specNames(specs); !slices.Equal(got, want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
}

func TestAgentJobReconcilerRequeuesWhileAgentNotReady(t *testing.T) {
	tenant, job, scheme := pendingFixture("spawn-ns")
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant, job).
		WithStatusSubresource(&v1alpha1.AgentJob{}).Build()
	adapter := newFakeAdapter()
	adapter.failSpawn = 2
	adapter.spawnErr = fmt.Errorf("staging: %w", agent.ErrNotReady)
	r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: adapter}
	ctx := context.Background()
	key := types.NamespacedName{Name: "spawn-job", Namespace: "spawn-ns"}

	result, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key})
	if err != nil || result.RequeueAfter != 5*time.Second {
		t.Fatalf("expected a requeue without an error, got %v, %v", result, err)
	}
	got := &v1alpha1.AgentJob{}
	if err := fakeClient.Get(ctx, key, got); err != nil {
		t.Fatal(err)
	}
	if len(got.Status.AgentIDs) != 1 || got.Status.Phase != "Pending" {
		t.Fatalf("expected the spawned agent tracked on a Pending job, got %q %v", got.Status.Phase, got.Status.AgentIDs)
	}
}

// Status is writable by more than the operator: an ID that is not one of the
// job's own agents must never be terminated, and fails the job.
func TestAgentJobReconcilerIgnoresAgentsOfOthers(t *testing.T) {
	for _, phase := range []string{"Running", "Terminating"} {
		t.Run(phase, func(t *testing.T) {
			_, job, scheme := pendingFixture("spawn-ns")
			job.Finalizers = []string{"muto.io/agentjob-cleanup"}
			job.Status = v1alpha1.AgentJobStatus{Phase: phase, AgentIDs: []string{"victim"}}
			fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(job).
				WithStatusSubresource(&v1alpha1.AgentJob{}).Build()
			adapter := newFakeAdapter()
			adapter.foreign = map[string]bool{"victim": true}
			r := &reconcilers.AgentJobReconciler{Client: fakeClient, Scheme: scheme, Adapter: adapter}
			key := types.NamespacedName{Name: "spawn-job", Namespace: "spawn-ns"}

			if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
				t.Fatal(err)
			}
			if len(adapter.terminated) != 0 || adapter.polls["victim"] != 0 {
				t.Fatalf("acted on a foreign agent: terminated %v, polls %v", adapter.terminated, adapter.polls)
			}
			if phase == "Running" {
				got := &v1alpha1.AgentJob{}
				if err := fakeClient.Get(context.Background(), key, got); err != nil {
					t.Fatal(err)
				}
				if got.Status.Phase != "Failed" {
					t.Errorf("phase = %q, want Failed", got.Status.Phase)
				}
			}
		})
	}
}
