package helm_test

import (
	"os"
	"strings"
	"testing"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// Election needs both the env var and the RBAC.
func TestLeaderElectionIsDeployed(t *testing.T) {
	const env = "- name: MUTO_LEADER_ELECT\n              value: \"true\""
	if !strings.Contains(readFile(t, "../../deploy/helm/muto/templates/deployment-operator.yaml"), env) {
		t.Error("the chart does not enable leader election")
	}
	const leases = `resources: ["leases"]
    verbs: ["get", "create", "update"]`
	const events = `resources: ["events"]
    verbs: ["create", "patch"]`
	for _, path := range []string{
		"../../deploy/helm/muto/templates/leader-election-rbac.yaml",
		"../../deploy/rbac/leader-election.yaml",
	} {
		manifest := readFile(t, path)
		for _, want := range []string{"kind: Role\n", "kind: RoleBinding\n", leases, events} {
			if !strings.Contains(manifest, want) {
				t.Errorf("%s: missing %q", path, want)
			}
		}
	}
}
