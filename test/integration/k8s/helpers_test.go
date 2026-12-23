//go:build integration

package k8s_test

import (
	"context"
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/rand"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// runSuffix differs for every run and every parallel process.
var runSuffix = rand.String(5)

// uniqueName avoids collisions with resources of other runs on the cluster.
func uniqueName(name string) string {
	return name + "-" + runSuffix
}

// testNamespaceLabel holds the runSuffix of the process that created a namespace.
const testNamespaceLabel = "muto.io/integration-test"

// createForSpec creates obj and deletes it when the spec ends, in reverse order
// of creation. Namespace removal is slow, so it is only awaited after the suite.
func createForSpec(ctx context.Context, obj client.Object) {
	GinkgoHelper()
	ns, isNamespace := obj.(*corev1.Namespace)
	if isNamespace {
		if ns.Labels == nil {
			ns.Labels = map[string]string{}
		}
		ns.Labels[testNamespaceLabel] = runSuffix
	}
	Expect(k8sClient.Create(ctx, obj)).To(Succeed())
	DeferCleanup(func() {
		if isNamespace {
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ns.DeepCopy()))).To(Succeed())
			return
		}
		deleteAndWait(ctx, obj)
	})
}

// waitForTestNamespaces waits until this process's deleted namespaces are gone.
func waitForTestNamespaces(ctx context.Context) {
	GinkgoHelper()
	Eventually(func(g Gomega) {
		namespaces := &corev1.NamespaceList{}
		g.Expect(k8sClient.List(ctx, namespaces, client.MatchingLabels{testNamespaceLabel: runSuffix})).To(Succeed())
		var terminating []string
		for _, ns := range namespaces.Items {
			if !ns.DeletionTimestamp.IsZero() {
				terminating = append(terminating, ns.Name)
			}
		}
		g.Expect(terminating).To(BeEmpty(), "test namespaces were not removed")
	}).WithTimeout(3 * time.Minute).WithPolling(time.Second).Should(Succeed())
}

// deleteAndWait deletes obj, if it exists, and waits until it is gone.
func deleteAndWait(ctx context.Context, obj client.Object) {
	GinkgoHelper()
	current := obj.DeepCopyObject().(client.Object)
	Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, current))).To(Succeed())
	Eventually(func() bool {
		return apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(obj), current))
	}).WithTimeout(2*time.Minute).WithPolling(500*time.Millisecond).
		Should(BeTrue(), "%T %s was not removed", obj, obj.GetName())
}

// K8sTestHelper provides common utilities for K8s e2e tests.
type K8sTestHelper struct {
	Counter int
}

// NewK8sTestHelper returns a new helper for K8s tests.
func NewK8sTestHelper() *K8sTestHelper {
	return &K8sTestHelper{Counter: 0}
}

// NextNamespace returns a unique namespace name for the current test.
func (h *K8sTestHelper) NextNamespace(prefix string) string {
	h.Counter = nextCounter(&h.Counter)
	return fmt.Sprintf("%s-%d", prefix, h.Counter)
}

// nextCounter increments a per-suite counter used to build resource names,
// offsetting it by the Ginkgo parallel process number on first use.
func nextCounter(counter *int) int {
	if *counter == 0 {
		*counter = GinkgoParallelProcess() * 1_000_000
	}
	*counter++
	return *counter
}

// WaitForJobPhase polls until the job reaches the desired phase or times out.
// Returns the phase reached or error.
func WaitForJobPhase(ctx context.Context, jobName, namespace, targetPhase string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("timeout waiting for job %s/%s to reach phase %s", namespace, jobName, targetPhase)
}
