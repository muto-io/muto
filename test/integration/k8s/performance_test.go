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

// Far above the measured times, so only a large slowdown fails.
// See docs/testing/performance-baselines.md.
const (
	singleAgentLimit = 45 * time.Second
	fiveAgentLimit   = 30 * time.Second
	threeJobsLimit   = 30 * time.Second
)

// Serial: other specs running alongside would skew the timings.
var _ = Describe("Performance baselines", Serial, func() {
	ctx := context.Background()
	var nsName, tenantName string
	var counter int

	BeforeEach(func() {
		n := nextCounter(&counter)
		nsName = uniqueName(fmt.Sprintf("perf-%d", n))
		tenantName = uniqueName(fmt.Sprintf("perf-tenant-%d", n))
		createForSpec(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: nsName}})
		createForSpec(ctx, &v1alpha1.Tenant{
			ObjectMeta: metav1.ObjectMeta{Name: tenantName, Namespace: nsName},
			Spec: v1alpha1.TenantSpec{
				Namespace:     nsName,
				IsolationTier: "shared",
				MessageBus:    v1alpha1.TenantBusSpec{Type: "nats"},
			},
		})
	})

	// measure times jobs from submission until all are Running with their Pods.
	measure := func(limit time.Duration, replicas int32, jobs ...string) {
		GinkgoHelper()
		start := time.Now()
		for _, name := range jobs {
			Expect(k8sClient.Create(ctx, &v1alpha1.AgentJob{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: nsName},
				Spec: v1alpha1.AgentJobSpec{
					TenantRef: tenantName,
					Trigger:   v1alpha1.TriggerSpec{Type: "event"},
					Agents: []v1alpha1.AgentRoleSpec{
						{Role: "worker", Image: "busybox:latest", MaxReplicas: replicas},
					},
					MessageBus: v1alpha1.JobBusSpec{Topic: "tenant." + tenantName + "." + name},
				},
			})).To(Succeed())
		}

		Eventually(func(g Gomega) {
			for _, name := range jobs {
				job := &v1alpha1.AgentJob{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: name, Namespace: nsName}, job)).To(Succeed())
				g.Expect(job.Status.Phase).To(Equal("Running"))
				pods := &corev1.PodList{}
				g.Expect(k8sClient.List(ctx, pods, client.InNamespace(nsName),
					client.MatchingLabels{"muto.io/job": name})).To(Succeed())
				g.Expect(pods.Items).To(HaveLen(int(replicas)))
				for _, pod := range pods.Items {
					g.Expect(pod.Status.Phase).To(Equal(corev1.PodRunning))
				}
			}
			// Give up at the limit: a stuck cluster (#185) must not use up the CI job.
		}).WithTimeout(limit).WithPolling(200*time.Millisecond).
			Should(Succeed(), describePods(ctx, nsName))

		elapsed := time.Since(start)
		AddReportEntry("duration", elapsed.Round(time.Millisecond).String())
		Expect(elapsed).To(BeNumerically("<", limit))
	}

	It("starts a single-agent job in time", func() {
		measure(singleAgentLimit, 1, "perf-single")
	})

	It("starts a five-agent job in time", func() {
		measure(fiveAgentLimit, 5, "perf-five")
	})

	It("starts three jobs in time", func() {
		measure(threeJobsLimit, 1, "perf-batch-1", "perf-batch-2", "perf-batch-3")
	})
})
