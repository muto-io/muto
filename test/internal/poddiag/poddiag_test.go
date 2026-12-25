// SPDX-License-Identifier: Apache-2.0
package poddiag_test

import (
	"testing"

	"github.com/muto-io/muto/test/internal/poddiag"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestDescribeGivesWaitingReasonAndPodEvents(t *testing.T) {
	pod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "a"},
		Status: corev1.PodStatus{
			Phase: corev1.PodPending,
			ContainerStatuses: []corev1.ContainerStatus{{Name: "worker", State: corev1.ContainerState{
				Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: "Back-off pulling image"},
			}}},
		},
	}
	events := []corev1.Event{
		{InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "a"}, Reason: "Failed", Count: 3, Message: "pull QPS exceeded"},
		{InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "a"}, Reason: "Scheduled", Message: "assigned"},
		{InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "other"}, Reason: "Failed", Message: "not ours"},
	}
	want := "a: phase=Pending; worker waiting: ImagePullBackOff: Back-off pulling image; event Failed (x3): pull QPS exceeded; event Scheduled: assigned"
	if got := poddiag.Describe([]corev1.Pod{pod}, events); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDescribeShowsUnmetConditions(t *testing.T) {
	pod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "a"},
		Status: corev1.PodStatus{Phase: corev1.PodPending, Conditions: []corev1.PodCondition{
			{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: "Unschedulable", Message: "Too many pods"},
		}},
	}
	want := "a: phase=Pending; PodScheduled=False: Unschedulable: Too many pods"
	if got := poddiag.Describe([]corev1.Pod{pod}, nil); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDescribeSaysWhenThereAreNoPods(t *testing.T) {
	if got := poddiag.Describe(nil, nil); got != "no pods" {
		t.Errorf("got %q, want %q", got, "no pods")
	}
}
