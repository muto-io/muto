package deploy_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func files(t *testing.T, pattern string) map[string]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", pattern))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no files match %s: %v", pattern, err)
	}
	out := map[string]string{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(p)] = string(b)
	}
	return out
}

func TestActionsArePinnedByCommit(t *testing.T) {
	uses := regexp.MustCompile(`(?m)^\s*(?:- )?uses:\s*(\S+)`)
	pinned := regexp.MustCompile(`^\./|@[0-9a-f]{40}$`)
	for name, body := range files(t, ".github/workflows/*.y*ml") {
		for _, m := range uses.FindAllStringSubmatch(body, -1) {
			if !pinned.MatchString(m[1]) {
				t.Errorf("%s: %s is not pinned to a commit", name, m[1])
			}
		}
		if strings.Contains(body, "version: latest") {
			t.Errorf("%s: a tool version is not pinned", name)
		}
		if n := strings.Count(body, "kind-linux-amd64\n"); n != strings.Count(body, "sha256sum --check") {
			t.Errorf("%s: kind is downloaded without a checksum", name)
		}
	}
}

func TestBaseImagesArePinnedByDigest(t *testing.T) {
	from := regexp.MustCompile(`(?m)^FROM\s+(\S+)`)
	for name, body := range files(t, "Dockerfile*") {
		for _, m := range from.FindAllStringSubmatch(body, -1) {
			if !strings.Contains(m[1], "@sha256:") {
				t.Errorf("%s: %s has no digest", name, m[1])
			}
		}
	}
}

func TestDependabotNeedsAReviewAndACooldown(t *testing.T) {
	workflow := files(t, ".github/workflows/dependabot-auto-merge.yaml")["dependabot-auto-merge.yaml"]
	if strings.Contains(workflow, "APPROVE") {
		t.Error("the workflow approves pull requests")
	}
	if !strings.Contains(workflow, "github.event.pull_request.user.login == 'dependabot[bot]'") {
		t.Error("the workflow must check who opened the pull request")
	}
	config := files(t, ".github/dependabot.yml")["dependabot.yml"]
	if e, c := strings.Count(config, "package-ecosystem:"), strings.Count(config, "cooldown:"); e != c {
		t.Errorf("%d ecosystems, %d cooldowns", e, c)
	}
}

func TestReleaseIsSignedWithSBOM(t *testing.T) {
	release := files(t, ".github/workflows/release.yml")["release.yml"]
	if n := strings.Count(release, "cosign sign --yes"); n != 3 {
		t.Errorf("want 3 signing commands (two images, one chart), got %d", n)
	}
	if n := strings.Count(release, "sbom: true"); n != 2 {
		t.Errorf("want an SBOM for both images, got %d", n)
	}
}
