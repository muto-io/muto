//go:build integration

package k8s_test

import (
	"context"
	"fmt"
	"time"

	"github.com/muto-io/muto/test/internal/nsdiag"
	"github.com/muto-io/muto/test/internal/poddiag"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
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
			deleteNamespace(ctx, ns.Name)
			return
		}
		deleteAndWait(ctx, obj)
	})
}

// deleteNamespace deletes a namespace and force-deletes its Pods: older kubelets
// otherwise hold a just-created Pod for about 2 minutes.
func deleteNamespace(ctx context.Context, name string) {
	GinkgoHelper()
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
	Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ns))).To(Succeed())
	// After the namespace, so that no new Pods can appear.
	Expect(k8sClient.DeleteAllOf(ctx, &corev1.Pod{}, client.InNamespace(name), client.GracePeriodSeconds(0))).To(Succeed())
}

// describePods describes a namespace's Pods for a failure message.
func describePods(ctx context.Context, namespace string) func() string {
	return func() string {
		pods := &corev1.PodList{}
		events := &corev1.EventList{}
		if err := k8sClient.List(ctx, pods, client.InNamespace(namespace)); err != nil {
			return "cannot list pods: " + err.Error()
		}
		if err := k8sClient.List(ctx, events, client.InNamespace(namespace)); err != nil {
			return "cannot list events: " + err.Error()
		}
		return poddiag.Describe(pods.Items, events.Items)
	}
}

// slowNamespaceRemoval is when the wait logs what blocks the removal.
const slowNamespaceRemoval = 30 * time.Second

// deleteNamespaceAtSuiteEnd deletes a namespace the operator created, labelling
// it so that waitForTestNamespaces checks it.
func deleteNamespaceAtSuiteEnd(ctx context.Context, name string) {
	GinkgoHelper()
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
	label := fmt.Sprintf(`{"metadata":{"labels":{%q:%q}}}`, testNamespaceLabel, runSuffix)
	err := k8sClient.Patch(ctx, ns, client.RawPatch(types.MergePatchType, []byte(label)))
	Expect(client.IgnoreNotFound(err)).To(Succeed())
	deleteNamespace(ctx, name)
}

// waitForTestNamespaces waits until this process's deleted namespaces are gone.
func waitForTestNamespaces(ctx context.Context) {
	GinkgoHelper()
	start := time.Now()
	reported := false
	Eventually(func(g Gomega) {
		namespaces := &corev1.NamespaceList{}
		g.Expect(k8sClient.List(ctx, namespaces, client.MatchingLabels{testNamespaceLabel: runSuffix})).To(Succeed())
		var terminating []corev1.Namespace
		var names []string
		for _, ns := range namespaces.Items {
			if !ns.DeletionTimestamp.IsZero() {
				terminating = append(terminating, ns)
				names = append(names, ns.Name)
			}
		}
		if !reported && len(names) > 0 && time.Since(start) > slowNamespaceRemoval {
			reported = true
			GinkgoWriter.Printf("slow namespace removal after %s:\n%s\n", slowNamespaceRemoval, nsdiag.Describe(terminating))
		}
		g.Expect(names).To(BeEmpty(), "test namespaces were not removed:\n%s", nsdiag.Describe(terminating))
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
