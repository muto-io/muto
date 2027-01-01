package k8s_test

import (
	"context"
	"testing"

	"github.com/muto-io/muto/core/agent"
	k8sadapter "github.com/muto-io/muto/platform/k8s"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestAgentPodHasSafeDefaults(t *testing.T) {
	c := fake.NewClientBuilder().Build()
	if _, err := k8sadapter.NewK8sAdapter(c, "ns").SpawnAgent(context.Background(), &agent.Spec{
		TenantRef: "acme", Agents: []agent.AgentRole{{Role: "worker", Image: "hello-world"}},
	}); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{}
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "ns", Name: "muto-acme-worker"}, pod); err != nil {
		t.Fatal(err)
	}

	if m := pod.Spec.AutomountServiceAccountToken; m == nil || *m {
		t.Error("service account token is mounted")
	}
	if s := pod.Spec.SecurityContext; s == nil || s.SeccompProfile == nil || s.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
		t.Error("no RuntimeDefault seccomp profile")
	}
	sc := pod.Spec.Containers[0].SecurityContext
	if sc == nil || sc.AllowPrivilegeEscalation == nil || *sc.AllowPrivilegeEscalation {
		t.Fatal("privilege escalation is allowed")
	}
	// Images that run as root must keep working.
	if sc.RunAsNonRoot != nil || pod.Spec.SecurityContext.RunAsNonRoot != nil || sc.Capabilities != nil {
		t.Error("agent pods must not force non-root or drop capabilities")
	}
}
