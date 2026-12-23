//go:build integration

package k8s_test

import (
	"context"
	"fmt"
	"time"

	v1alpha1 "github.com/muto-io/muto/platform/k8s/types/v1alpha1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var _ = Describe("Tenant", func() {
	ctx := context.Background()

	Describe("creating a Tenant CR", func() {
		var (
			tenant     *v1alpha1.Tenant
			tenantName string
			agentsNS   string
		)

		BeforeEach(func() {
			// Tenant is cluster-scoped, so the name must be unique across
			tenantName = uniqueName(fmt.Sprintf("integration-tenant-%d", GinkgoParallelProcess()))
			agentsNS = uniqueName(fmt.Sprintf("integration-tenant-agents-%d", GinkgoParallelProcess()))
			tenant = &v1alpha1.Tenant{
				ObjectMeta: metav1.ObjectMeta{Name: tenantName},
				Spec: v1alpha1.TenantSpec{
					Namespace:     agentsNS,
					IsolationTier: "shared",
					MessageBus:    v1alpha1.TenantBusSpec{Type: "nats"},
				},
			}
			// The TenantReconciler creates this namespace, so remove it explicitly.
			agentsNamespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: agentsNS}}
			DeferCleanup(func() { deleteAndWait(ctx, agentsNamespace) })
			createForSpec(ctx, tenant)
		})

		It("creates the target namespace with muto.io/tenant label", func() {
			Eventually(func(g Gomega) {
				ns := &corev1.Namespace{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: agentsNS}, ns)).
					To(Succeed())
				g.Expect(ns.Labels["muto.io/tenant"]).To(Equal(tenantName))
			}).WithTimeout(15 * time.Second).WithPolling(300 * time.Millisecond).Should(Succeed())
		})

		It("sets Tenant status.ready=true", func() {
			Eventually(func(g Gomega) {
				updated := &v1alpha1.Tenant{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: tenantName}, updated)).
					To(Succeed())
				g.Expect(updated.Status.Ready).To(BeTrue())
			}).WithTimeout(15 * time.Second).WithPolling(300 * time.Millisecond).Should(Succeed())
		})
	})
})
