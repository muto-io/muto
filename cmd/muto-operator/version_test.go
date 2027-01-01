package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The release stamps the version with -ldflags, which Go silently ignores if
// the variable does not exist.
func TestBinaryLogsStampedVersion(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "muto-operator")
	if out, err := exec.Command("go", "build", "-ldflags=-X main.version=v9.9.9", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	// Without a cluster the command exits right after it has started.
	cmd := exec.Command(bin)
	cmd.Env = []string{"KUBECONFIG=/nonexistent", "HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}
	out, _ := cmd.CombinedOutput()
	if !strings.Contains(string(out), "v9.9.9") {
		t.Errorf("version not logged:\n%s", out)
	}
}
