// Package helm_test checks the Helm chart without the helm binary.
package helm_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Without the annotation, helm uninstall deletes the CRDs and all their objects.
func TestChartKeepsCRDs(t *testing.T) {
	templates, err := filepath.Glob("../../deploy/helm/muto/templates/crds/*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(templates) == 0 {
		t.Fatal("no chart CRDs found")
	}
	for _, path := range templates {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "\n  annotations:\n    helm.sh/resource-policy: keep\n") {
			t.Errorf("%s: missing the helm.sh/resource-policy: keep annotation", path)
		}
	}
}
