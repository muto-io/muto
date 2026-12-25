// SPDX-License-Identifier: Apache-2.0

// Package deploy_test checks the files shipped under deploy/.
package deploy_test

import (
	"bytes"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const profile = "../../deploy/cf/.profile"

// source mimics the CF launcher; "started" means the app would start.
func source(t *testing.T, env ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := exec.Command("bash", "-c", `source "$1"; echo started`, "_", profile)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, env...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	return out.String(), errOut.String(), err
}

// wrap breaks lines as base64(1) does.
func wrap(s string) string {
	var b strings.Builder
	for len(s) > 76 {
		b.WriteString(s[:76] + "\n")
		s = s[76:]
	}
	b.WriteString(s)
	return b.String()
}

func TestProfileWritesKubeconfig(t *testing.T) {
	want := strings.Repeat("apiVersion: v1\n", 20)
	encoded := base64.StdEncoding.EncodeToString([]byte(want))

	for name, tc := range map[string]struct {
		value    string
		existing bool
	}{
		"unwrapped":     {value: encoded},
		"wrapped":       {value: wrap(encoded)},
		"existing file": {value: encoded, existing: true},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "kubeconfig")
			if tc.existing {
				if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			stdout, stderr, err := source(t, "KUBECONFIG="+path, "KUBECONFIG_B64="+tc.value)

			if err != nil || stdout != "started\n" {
				t.Fatalf("err = %v, stdout = %q, stderr = %q", err, stdout, stderr)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != want {
				t.Errorf("kubeconfig = %q, want %q", got, want)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if mode := info.Mode().Perm(); mode != 0o600 {
				t.Errorf("mode = %o, want 600", mode)
			}
		})
	}
}

func TestProfileRejectsBadInput(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("apiVersion: v1\n", 20)))

	for name, tc := range map[string]struct {
		env    []string
		noPath bool
		want   string
	}{
		"unset":            {want: "KUBECONFIG_B64"},
		"empty":            {env: []string{"KUBECONFIG_B64="}, want: "KUBECONFIG_B64"},
		"not base64":       {env: []string{"KUBECONFIG_B64=!!!"}, want: "KUBECONFIG_B64"},
		"truncated":        {env: []string{"KUBECONFIG_B64=" + encoded[:len(encoded)-3]}, want: "KUBECONFIG_B64"},
		"KUBECONFIG unset": {env: []string{"KUBECONFIG_B64=" + encoded}, noPath: true, want: "KUBECONFIG"},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "kubeconfig")
			env := tc.env
			if !tc.noPath {
				env = append(env, "KUBECONFIG="+path)
			}

			stdout, stderr, err := source(t, env...)

			if err == nil || strings.Contains(stdout, "started") {
				t.Errorf("start was not failed: err = %v, stdout = %q", err, stdout)
			}
			if !strings.Contains(stderr, tc.want) || !strings.Contains(stderr, "deploy/cf/README.md") {
				t.Errorf("stderr = %q, want it to name %s and the README", stderr, tc.want)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Errorf("kubeconfig was left behind (stat err = %v)", err)
			}
		})
	}
}
