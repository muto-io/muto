// SPDX-License-Identifier: Apache-2.0

// Package docs_test checks the documentation against the code.
package docs_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const repoRoot = "../.."

var (
	nameInDocs = regexp.MustCompile(`\bMUTO_[A-Z0-9_]*`)
	nameInCode = regexp.MustCompile(`"(MUTO_[A-Z0-9_]+)"`)
)

// mutoNames returns the variables named in a line, skipping wildcards and
// placeholders such as MUTO_TLS_* and MUTO_<NAME>.
func mutoNames(line string) []string {
	var names []string
	for _, m := range nameInDocs.FindAllStringIndex(line, -1) {
		name := line[m[0]:m[1]]
		// A trailing * is a wildcard unless it closes *emphasis*.
		wildcard := strings.HasPrefix(line[m[1]:], "*") && !strings.HasSuffix(line[:m[0]], "*")
		if strings.HasSuffix(name, "_") || wildcard {
			continue
		}
		names = append(names, name)
	}
	return names
}

// knownNames returns the variables written as a whole string literal.
func knownNames(goSource string) []string {
	var names []string
	for _, m := range nameInCode.FindAllStringSubmatch(goSource, -1) {
		names = append(names, m[1])
	}
	return names
}

// repoFiles returns the root-relative paths that keep accepts.
func repoFiles(t *testing.T, keep func(path string) bool) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(repoRoot, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			// Hidden directories hold worktrees and tooling.
			if rel != "." && strings.HasPrefix(d.Name(), ".") || rel == "docs/superpowers" || rel == "site" {
				return filepath.SkipDir
			}
			return nil
		}
		if keep(rel) {
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", repoRoot, err)
	}
	return files
}

func readRepoFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(repoRoot, path))
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(content)
}

func isChecked(path string) bool {
	switch ext := filepath.Ext(path); {
	case path == "README.md", path == "CONTRIBUTING.md":
		return true
	case strings.HasPrefix(path, "docs/"):
		return ext == ".md" || ext == ".yaml" || ext == ".yml"
	case strings.HasPrefix(path, "deploy/"):
		return ext == ".md"
	}
	return false
}

func TestDocsNameOnlyKnownEnvVars(t *testing.T) {
	var known []string
	for _, path := range repoFiles(t, func(path string) bool {
		// Skip this file's fixtures.
		return strings.HasSuffix(path, ".go") && path != "test/docs/env_vars_test.go"
	}) {
		known = append(known, knownNames(readRepoFile(t, path))...)
	}
	docs := repoFiles(t, isChecked)
	if len(known) == 0 || len(docs) == 0 {
		t.Fatalf("found %d variables and %d documentation files; is %s the repository root?",
			len(known), len(docs), repoRoot)
	}
	for _, path := range docs {
		for i, line := range strings.Split(readRepoFile(t, path), "\n") {
			for _, name := range mutoNames(line) {
				if !slices.Contains(known, name) {
					t.Errorf("%s:%d: %s is not read or set by any Go code", path, i+1, name)
				}
			}
		}
	}
}

func TestMutoNames(t *testing.T) {
	line := "`MUTO_ROLE` MUTO_A=1 MUTO_*, MUTO_TLS_*, MUTO_WEBHOOK* MUTO_<NAME> XMUTO_B **MUTO_BOLD** *MUTO_ITALIC*"
	want := []string{"MUTO_ROLE", "MUTO_A", "MUTO_BOLD", "MUTO_ITALIC"}
	if got := mutoNames(line); !slices.Equal(got, want) {
		t.Errorf("mutoNames() = %v, want %v", got, want)
	}
}

func TestKnownNames(t *testing.T) {
	src := "// MUTO_COMMENT\nos.Getenv(\"MUTO_REAL\")\nerr(\"set MUTO_INSIDE first\")"
	want := []string{"MUTO_REAL"}
	if got := knownNames(src); !slices.Equal(got, want) {
		t.Errorf("knownNames() = %v, want %v", got, want)
	}
}
