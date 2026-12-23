// Package helm_test checks the Helm chart without needing the helm binary.
package helm_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"sigs.k8s.io/yaml"
)

// readCRD parses a CRD file, dropping the Helm directive lines a chart template
// adds around it.
func readCRD(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "{{") {
			lines = append(lines, line)
		}
	}
	crd := map[string]any{}
	if err := yaml.Unmarshal([]byte(strings.Join(lines, "\n")), &crd); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	// Set only on the chart copy, so it is not a difference in the schema.
	if meta, ok := crd["metadata"].(map[string]any); ok {
		if annotations, ok := meta["annotations"].(map[string]any); ok {
			delete(annotations, "helm.sh/resource-policy")
		}
	}
	return crd
}

// make generate only writes deploy/crds, so the chart copies are updated by hand.
func TestChartCRDsMatchGeneratedCRDs(t *testing.T) {
	generated, err := filepath.Glob("../../deploy/crds/muto.io_*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	templates, err := filepath.Glob("../../deploy/helm/muto/templates/crds/*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(generated) == 0 || len(generated) != len(templates) {
		t.Fatalf("got %d generated CRDs and %d chart CRDs", len(generated), len(templates))
	}
	for _, path := range generated {
		name := strings.TrimPrefix(filepath.Base(path), "muto.io_")
		t.Run(name, func(t *testing.T) {
			template := filepath.Join("../../deploy/helm/muto/templates/crds", name)
			if diff := cmp.Diff(readCRD(t, path), readCRD(t, template)); diff != "" {
				t.Errorf("%s differs from %s (-generated +chart):\n%s", template, path, diff)
			}
		})
	}
}
