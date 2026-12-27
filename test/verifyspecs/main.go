// SPDX-License-Identifier: Apache-2.0

// Command verifyspecs fails if a Ginkgo JSON report shows specs that did not run.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/onsi/ginkgo/v2/types"
)

func main() {
	path := flag.String("report", "", "Ginkgo JSON report")
	allowSkip := flag.String("allow-skip", "", "skip message that is expected")
	flag.Parse()

	if err := run(*path, *allowSkip); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(path, allowSkip string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var reports []types.Report
	if err := json.Unmarshal(data, &reports); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	summary, err := check(reports, allowSkip)
	fmt.Printf("%s: %s\n", path, summary)
	return err
}

// check counts the specs and returns an error for each one that failed or did
// not run for an unexpected reason.
func check(reports []types.Report, allowSkip string) (string, error) {
	var ran, skipped, failed int
	var problems []error
	for _, report := range reports {
		for _, s := range report.SpecReports {
			if s.LeafNodeType != types.NodeTypeIt {
				continue
			}
			switch s.State {
			case types.SpecStatePassed:
				ran++
			case types.SpecStateSkipped:
				skipped++
				if allowSkip == "" || s.Failure.Message != allowSkip {
					problems = append(problems, fmt.Errorf("%s: skipped: %s", s.FullText(), s.Failure.Message))
				}
			case types.SpecStatePending:
				skipped++
				problems = append(problems, fmt.Errorf("%s: pending", s.FullText()))
			default:
				ran++
				failed++
				problems = append(problems, fmt.Errorf("%s: %s", s.FullText(), s.State))
			}
		}
	}
	if ran == 0 {
		problems = append(problems, errors.New("no specs ran"))
	}
	return fmt.Sprintf("%d run, %d skipped, %d failed", ran, skipped, failed), errors.Join(problems...)
}
