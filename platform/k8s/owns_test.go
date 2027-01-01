package k8s_test

import (
	"context"
	"testing"

	"github.com/muto-io/muto/core/agent"
	k8sadapter "github.com/muto-io/muto/platform/k8s"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestK8sAdapterOwnsAgent(t *testing.T) {
	pod := func(name, job string) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: "team", Labels: map[string]string{"muto.io/job": job},
		}}
	}
	a := k8sadapter.NewK8sAdapter(fake.NewClientBuilder().WithObjects(
		pod("mine", "job"), pod("theirs", "other")).Build(), "default")
	owner := agent.Owner{Namespace: "team", Job: "job", UID: "uid-1"}
	for id, want := range map[string]bool{
		"team/mine":    true,
		"team/gone":    true, // nothing left to protect; the job must still finish
		"team/theirs":  false,
		"mine":         false, // would mean a Pod in the operator's namespace
		"default/mine": false,
	} {
		got, err := a.OwnsAgent(context.Background(), id, owner)
		if err != nil || got != want {
			t.Errorf("OwnsAgent(%q) = %v, %v; want %v", id, got, err, want)
		}
	}
}
