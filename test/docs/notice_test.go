package docs_test

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// NOTICE must name exactly the modules compiled into the product.
func TestNoticeMatchesDependencies(t *testing.T) {
	cmd := exec.Command("go", "list", "-deps", "-f",
		"{{with .Module}}{{if not .Main}}{{.Path}}{{end}}{{end}}",
		"./cmd/...", "./core/...", "./platform/...", "./mcp/...")
	cmd.Dir = "../.."
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for _, module := range strings.Fields(string(out)) {
		used[module] = true
	}

	notice, err := os.ReadFile("../../NOTICE")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^- (\S+): \S`).FindAllStringSubmatch(string(notice), -1) {
		listed[m[1]] = true
	}

	for module := range used {
		if !listed[module] {
			t.Errorf("NOTICE lacks %s", module)
		}
	}
	for module := range listed {
		if !used[module] {
			t.Errorf("NOTICE lists %s, which is not used", module)
		}
	}
}
