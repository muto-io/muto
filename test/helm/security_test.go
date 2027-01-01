package helm_test

import (
	"strings"
	"testing"
)

var clusterRoles = []string{
	"../../deploy/helm/muto/templates/clusterrole.yaml",
	"../../deploy/rbac/role.yaml",
}

func TestClusterRoleGrantsOnlyWhatIsUsed(t *testing.T) {
	for _, path := range clusterRoles {
		manifest := readFile(t, path)
		for _, unused := range []string{"serviceaccounts", "rolebindings", `"roles"`, "statefulsets"} {
			if strings.Contains(manifest, unused) {
				t.Errorf("%s: still grants %s", path, unused)
			}
		}
		if !strings.Contains(manifest, "resources: [\"namespaces\"]\n    verbs: [\"get\", \"list\", \"watch\", \"create\"]") {
			t.Errorf("%s: namespaces must be limited to get, list, watch, create", path)
		}
	}
}

func TestOperatorIsHardened(t *testing.T) {
	template := readFile(t, "../../deploy/helm/muto/templates/deployment-operator.yaml")
	for _, want := range []string{
		"runAsNonRoot: true", "runAsUser: 65532", "readOnlyRootFilesystem: true",
		"allowPrivilegeEscalation: false", "drop: [\"ALL\"]", "type: RuntimeDefault",
	} {
		if !strings.Contains(template, want) {
			t.Errorf("operator deployment lacks %q", want)
		}
	}
}
