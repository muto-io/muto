package helm_test

import (
	"fmt"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

type job struct {
	Uses  string `json:"uses"`
	Needs any    `json:"needs"`
	Steps []struct {
		Run string `json:"run"`
	} `json:"steps"`
}

func releaseJobs(t *testing.T) map[string]job {
	t.Helper()
	var workflow struct {
		Jobs map[string]job `json:"jobs"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, "../../.github/workflows/release.yml")), &workflow); err != nil {
		t.Fatal(err)
	}
	return workflow.Jobs
}

func script(j job) string {
	var runs []string
	for _, step := range j.Steps {
		runs = append(runs, step.Run)
	}
	return strings.Join(runs, "\n")
}

// Each stage of a release must wait for the one before.
func TestReleaseJobOrder(t *testing.T) {
	jobs := releaseJobs(t)
	if got := jobs["test"].Uses; got != "./.github/workflows/ci.yml" {
		t.Errorf("test job uses %q, want the CI workflow", got)
	}
	for name, before := range map[string]string{
		"build-push":     "test",
		"publish-helm":   "build-push",
		"verify-public":  "publish-helm",
		"github-release": "verify-public",
	} {
		if !strings.Contains(fmt.Sprint(jobs[name].Needs), before) {
			t.Errorf("job %q does not need %q", name, before)
		}
	}
}

// The released chart must install the images of the same release.
func TestReleaseChartIsVersionedFromTag(t *testing.T) {
	run := script(releaseJobs(t)["publish-helm"])
	for _, want := range []string{"${GITHUB_REF_NAME#v}", `--version "$version"`, `--app-version "$version"`} {
		if !strings.Contains(run, want) {
			t.Errorf("publish-helm lacks %s", want)
		}
	}
}

// The images carry the binaries, so they need the license texts.
func TestImagesShipLicenses(t *testing.T) {
	for _, path := range []string{"../../Dockerfile.operator", "../../Dockerfile.mcp"} {
		if !strings.Contains(readFile(t, path), "\nCOPY LICENSE NOTICE THIRD_PARTY_LICENSES /\n") {
			t.Errorf("%s: does not copy the license files", path)
		}
	}
}
