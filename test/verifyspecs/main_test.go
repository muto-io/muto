// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"

	"github.com/onsi/ginkgo/v2/types"
)

func spec(state types.SpecState, message string) types.SpecReport {
	return types.SpecReport{
		LeafNodeType: types.NodeTypeIt,
		LeafNodeText: "does a thing",
		State:        state,
		Failure:      types.Failure{Message: message},
	}
}

func TestCheck(t *testing.T) {
	passed := spec(types.SpecStatePassed, "")
	beforeSuite := types.SpecReport{LeafNodeType: types.NodeTypeBeforeSuite, State: types.SpecStatePassed}

	for _, tc := range []struct {
		name      string
		specs     types.SpecReports
		allowSkip string
		summary   string
		wantErr   string
	}{
		{"all passed", types.SpecReports{beforeSuite, passed, passed}, "", "2 run, 0 skipped, 0 failed", ""},
		{"expected skip", types.SpecReports{passed, spec(types.SpecStateSkipped, "needs X")}, "needs X", "1 run, 1 skipped, 0 failed", ""},
		{"unexpected skip", types.SpecReports{passed, spec(types.SpecStateSkipped, "no cluster")}, "needs X", "1 run, 1 skipped, 0 failed", "does a thing: skipped: no cluster"},
		{"skip without message", types.SpecReports{passed, spec(types.SpecStateSkipped, "")}, "", "1 run, 1 skipped, 0 failed", "does a thing: skipped"},
		{"nothing ran", types.SpecReports{beforeSuite, spec(types.SpecStateSkipped, "needs X")}, "needs X", "0 run, 1 skipped, 0 failed", "no specs ran"},
		{"no specs", nil, "", "0 run, 0 skipped, 0 failed", "no specs ran"},
		{"failed", types.SpecReports{passed, spec(types.SpecStateFailed, "boom")}, "", "2 run, 0 skipped, 1 failed", "does a thing: failed"},
		{"panicked", types.SpecReports{spec(types.SpecStatePanicked, "")}, "", "1 run, 0 skipped, 1 failed", "does a thing: panicked"},
		{"pending", types.SpecReports{passed, spec(types.SpecStatePending, "")}, "", "1 run, 1 skipped, 0 failed", "does a thing: pending"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			summary, err := check([]types.Report{{SpecReports: tc.specs}}, tc.allowSkip)
			if summary != tc.summary {
				t.Errorf("summary = %q, want %q", summary, tc.summary)
			}
			switch {
			case tc.wantErr == "" && err != nil:
				t.Errorf("unexpected error: %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Errorf("error = %v, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}
