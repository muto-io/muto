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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var _ = Describe("Test namespace cleanup", func() {
	It("removes a namespace whose pods have only just been created", func() {
		ctx := context.Background()
		name := uniqueName(fmt.Sprintf("cleanup-%d", GinkgoParallelProcess()))
		Expect(k8sClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}})).To(Succeed())

		// Pods need the namespace's ServiceAccount.
		Eventually(func() error {
			return k8sClient.Get(ctx, client.ObjectKey{Namespace: name, Name: "default"}, &corev1.ServiceAccount{})
		}).WithTimeout(30 * time.Second).WithPolling(200 * time.Millisecond).Should(Succeed())

		for i := range 5 {
			Expect(k8sClient.Create(ctx, &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("agent-%d", i), Namespace: name},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "agent", Image: "busybox:latest"}}},
			})).To(Succeed())
		}

		deleteNamespace(ctx, name)

		Eventually(func() bool {
			err := k8sClient.Get(ctx, client.ObjectKey{Name: name}, &corev1.Namespace{})
			return apierrors.IsNotFound(err)
		}).WithTimeout(30 * time.Second).WithPolling(time.Second).Should(BeTrue())
	})
})
