package helm_test

import (
	"os/exec"
	"strings"
	"testing"
)

func helmTemplate(t *testing.T, args ...string) (string, error) {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}
	args = append([]string{"template", "m", "../../deploy/helm/muto", "--show-only", "templates/deployment-operator.yaml"}, args...)
	out, err := exec.Command("helm", args...).CombinedOutput()
	return string(out), err
}

func TestCFCredentialsComeFromSecret(t *testing.T) {
	out, err := helmTemplate(t, "--set", "cf.existingSecret=cf-creds")
	if err != nil {
		t.Fatal(out)
	}
	for _, key := range []string{"CF_USERNAME", "CF_PASSWORD"} {
		want := "- name: " + key + "\n              valueFrom:\n                secretKeyRef:\n                  name: \"cf-creds\"\n                  key: " + key
		if !strings.Contains(out, want) {
			t.Errorf("%s does not come from the secret:\n%s", key, out)
		}
	}

	out, err = helmTemplate(t)
	if err != nil || strings.Contains(out, "CF_PASSWORD") {
		t.Errorf("a default install must not need the secret: %v\n%s", err, out)
	}
}

func TestPlainCFCredentialsAreRefused(t *testing.T) {
	for _, key := range []string{"CF_USERNAME", "CF_PASSWORD"} {
		out, err := helmTemplate(t, "--set", "env."+key+"=x")
		if err == nil || !strings.Contains(out, "cf.existingSecret") {
			t.Errorf("env.%s: want a failure that names cf.existingSecret, got %v\n%s", key, err, out)
		}
	}
}
