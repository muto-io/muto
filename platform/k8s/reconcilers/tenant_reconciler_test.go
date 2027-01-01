package reconcilers_test

import (
	"context"
	"testing"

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
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestTenantReconcilerCreatesNamespace(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	tenant := &v1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: "acme"},
		Spec: v1alpha1.TenantSpec{
			Namespace:     "acme-agents",
			IsolationTier: "shared",
			MessageBus:    v1alpha1.TenantBusSpec{Type: "nats"},
		},
	}

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant).
		WithStatusSubresource(&v1alpha1.Tenant{}).Build()
	r := &reconcilers.TenantReconciler{Client: fakeClient, Scheme: scheme}

	_, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "acme"},
	})
	if err != nil {
		t.Fatal(err)
	}

	ns := &corev1.Namespace{}
	if err := fakeClient.Get(context.Background(), types.NamespacedName{Name: "acme-agents"}, ns); err != nil {
		t.Errorf("namespace acme-agents not created: %v", err)
	}
	if ns.Labels["muto.io/tenant"] != "acme" {
		t.Errorf("namespace missing muto.io/tenant label, got labels: %v", ns.Labels)
	}
}

// A Tenant stored before the CRD rejected dedicated gateways must still work,
// and deleting it must not need a manual step.
func TestTenantReconcilerNeedsNoGatewayAndNoFinalizer(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme) // what the operator registers: no appsv1

	for name, finalizers := range map[string][]string{"new": nil, "old": {"muto.io/tenant-cleanup"}} {
		t.Run(name, func(t *testing.T) {
			tenant := &v1alpha1.Tenant{
				ObjectMeta: metav1.ObjectMeta{Name: name, Finalizers: finalizers},
				Spec: v1alpha1.TenantSpec{
					Namespace:     name + "-ns",
					IsolationTier: "shared",
					MessageBus:    v1alpha1.TenantBusSpec{Type: "a2a", Dedicated: true},
				},
			}
			fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant).
				WithStatusSubresource(&v1alpha1.Tenant{}).Build()
			r := &reconcilers.TenantReconciler{Client: fakeClient, Scheme: scheme}
			key := types.NamespacedName{Name: name}

			if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
				t.Fatal(err)
			}
			got := &v1alpha1.Tenant{}
			if err := fakeClient.Get(context.Background(), key, got); err != nil {
				t.Fatal(err)
			}
			if !got.Status.Ready || len(got.Finalizers) != 0 {
				t.Errorf("ready = %v, finalizers = %v; want ready and none", got.Status.Ready, got.Finalizers)
			}
		})
	}
}

// A Tenant deleted while it carries the old finalizer must go away.
func TestTenantReconcilerReleasesDeletedTenant(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	tenant := &v1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: "gone", Finalizers: []string{"muto.io/tenant-cleanup"}},
		Spec:       v1alpha1.TenantSpec{Namespace: "gone-ns", IsolationTier: "shared"},
	}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant).Build()
	if err := fakeClient.Delete(context.Background(), tenant); err != nil {
		t.Fatal(err)
	}
	r := &reconcilers.TenantReconciler{Client: fakeClient, Scheme: scheme}
	key := types.NamespacedName{Name: "gone"}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	if err := fakeClient.Get(context.Background(), key, &v1alpha1.Tenant{}); !errors.IsNotFound(err) {
		t.Errorf("tenant still there: %v", err)
	}
}

func TestTenantReconcilerRecordsMetrics(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	tenant := &v1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: "metrics-tenant"},
		Spec: v1alpha1.TenantSpec{
			Namespace:     "metrics-tenant-agents",
			IsolationTier: "shared",
			MessageBus:    v1alpha1.TenantBusSpec{Type: "nats"},
		},
	}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tenant).
		WithStatusSubresource(&v1alpha1.Tenant{}).Build()
	r := &reconcilers.TenantReconciler{Client: fakeClient, Scheme: scheme}

	before := testutil.ToFloat64(metrics.ReconciliationsTotal.WithLabelValues("tenant", "success"))

	_, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "metrics-tenant"},
	})
	if err != nil {
		t.Fatal(err)
	}

	after := testutil.ToFloat64(metrics.ReconciliationsTotal.WithLabelValues("tenant", "success"))
	if after != before+1 {
		t.Errorf("ReconciliationsTotal{tenant,success} = %v, want %v", after, before+1)
	}
}
