// SPDX-License-Identifier: Apache-2.0
package nsdiag_test

import (
	"testing"

	"github.com/muto-io/muto/test/internal/nsdiag"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestDescribeListsTrueConditionsAndFinalizers(t *testing.T) {
	ns := corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "a", Finalizers: []string{"example.com/x"}},
		Spec:       corev1.NamespaceSpec{Finalizers: []corev1.FinalizerName{"kubernetes"}},
		Status: corev1.NamespaceStatus{Conditions: []corev1.NamespaceCondition{
			{Type: corev1.NamespaceContentRemaining, Status: corev1.ConditionTrue, Message: "pods has 1 resource instances"},
			{Type: corev1.NamespaceDeletionDiscoveryFailure, Status: corev1.ConditionFalse, Message: "ok"},
		}},
	}
	want := "a: finalizers=[kubernetes,example.com/x]; NamespaceContentRemaining: pods has 1 resource instances"
	if got := nsdiag.Describe([]corev1.Namespace{ns}); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDescribeNamesNamespaceWithoutConditions(t *testing.T) {
	got := nsdiag.Describe([]corev1.Namespace{
		{ObjectMeta: metav1.ObjectMeta{Name: "a"}},
		{ObjectMeta: metav1.ObjectMeta{Name: "b"}},
	})
	want := "a: finalizers=[]; no deletion conditions\nb: finalizers=[]; no deletion conditions"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDescribeEmpty(t *testing.T) {
	if got := nsdiag.Describe(nil); got != "" {
		t.Errorf("got %q, want empty", got)
	}
}
