package helm_test

import (
	"strings"
	"testing"
)

func TestTenantCRDRejectsDedicatedA2A(t *testing.T) {
	const rule = "rule: '!(self.type == ''a2a'' && has(self.dedicated) && self.dedicated)'"
	for _, path := range []string{
		"../../deploy/crds/muto.io_tenants.yaml",
		"../../deploy/helm/muto/templates/crds/tenants.yaml",
	} {
		if !strings.Contains(readFile(t, path), rule) {
			t.Errorf("%s: missing %s", path, rule)
		}
	}
}
