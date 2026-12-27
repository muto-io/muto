// SPDX-License-Identifier: Apache-2.0

package docs_test

import (
	"cmp"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// cfCommands is the command list of `cf help -a` from cf CLI 8.
var cfCommands = strings.Fields(`
add-network-policy add-plugin-repo allow-space-ssh api app apply-manifest apps auth
bind-route-service bind-running-security-group bind-security-group bind-service
bind-staging-security-group buildpacks cancel-deployment check-route
cleanup-outdated-service-bindings config continue-deployment copy-source create-app
create-app-manifest create-buildpack create-isolation-segment create-org create-org-quota
create-package create-private-domain create-route create-security-group create-service
create-service-broker create-service-key create-shared-domain create-space
create-space-quota create-user create-user-provided-service curl delete delete-buildpack
delete-isolation-segment delete-org delete-org-quota delete-orphaned-routes
delete-private-domain delete-route delete-security-group delete-service
delete-service-broker delete-service-key delete-shared-domain delete-space
delete-space-quota delete-user disable-feature-flag disable-org-isolation
disable-service-access disable-ssh disallow-space-ssh domains download-droplet droplets
enable-feature-flag enable-org-isolation enable-service-access enable-ssh env events
feature-flag feature-flags get-health-check get-readiness-health-check help install-plugin
isolation-segments labels list-plugin-repos login logout logs map-route marketplace
move-route network-policies oauth-token org org-quota org-quotas org-users orgs packages
passwd plugins purge-service-instance purge-service-offering push remove-network-policy
remove-plugin-repo rename rename-org rename-service rename-service-broker rename-space
repo-plugins reset-org-default-isolation-segment reset-space-isolation-segment restage
restart restart-app-instance revision revisions rollback route router-groups routes
run-task running-environment-variable-group running-security-groups scale security-group
security-groups service service-access service-brokers service-key service-keys services
set-droplet set-env set-health-check set-label set-org-default-isolation-segment
set-org-quota set-org-role set-space-isolation-segment set-space-quota set-space-role
share-private-domain share-route share-service space space-quota space-quotas
space-ssh-allowed space-users spaces ssh ssh-code ssh-enabled stack stacks stage-package
staging-environment-variable-group staging-security-groups start stop target task tasks
terminate-task unbind-route-service unbind-running-security-group unbind-security-group
unbind-service unbind-staging-security-group uninstall-plugin unmap-route unset-env
unset-label unset-org-role unset-space-quota unset-space-role unshare-private-domain
unshare-route unshare-service update-buildpack update-destination update-org-quota
update-route update-security-group update-service update-service-broker update-space-quota
update-stack update-user-provided-service upgrade-service version
	help version`)

var (
	cfCommand  = regexp.MustCompile(commandStart + `cf[ \t]+([a-z][a-z0-9-]*)`)
	binaryFlag = regexp.MustCompile(`(?:^[ \t]*(?:\$[ \t]+)?(?:[A-Z_]+=\S*[ \t]+)*(?:\./)?(?:bin/)?|bin/|go run \./cmd/)` +
		`muto-(?:operator|mcp)/?[ \t]+(--?[a-zA-Z][\w-]*)`)
	configMap = regexp.MustCompile(`\bmuto-config\b|\b(?:configmaps?|cm)[ /]muto-[\w-]+`)
	toolName  = regexp.MustCompile(`"name"\s*:\s*"([a-z]+(?:_[a-z]+)+)"`)
	// inlineTool matches inline code that reads as the name of an MCP tool.
	inlineTool    = regexp.MustCompile(`^(?:schedule|get|list|cancel|describe)_[a-z_]+$`)
	definedTool   = regexp.MustCompile(`NewTool\("([a-z_]+)"`)
	packageClause = regexp.MustCompile(`(?m)^package `)
	fileName      = regexp.MustCompile(`^// \S+\.go\b`)
	mdLink        = regexp.MustCompile(`\]\(([^()\s]+)(?:\s+"[^"]*")?\)`)
)

// checkReferences reports cf commands, binary flags, ConfigMaps and MCP tools that
// do not exist.
func checkReferences(markdown string, tools map[string]bool) []problem {
	var problems []problem
	report := func(line int, msg string) { problems = append(problems, problem{line, msg}) }
	checkCommand := func(line int, code string) {
		code = stripComment(code)
		for _, m := range cfCommand.FindAllStringSubmatch(code, -1) {
			if !slices.Contains(cfCommands, m[1]) {
				report(line, "cf "+m[1]+": not a cf CLI command")
			}
		}
		// Neither binary parses flags.
		if m := binaryFlag.FindStringSubmatch(code); m != nil {
			report(line, m[1]+": Muto's binaries take no flags")
		}
	}
	checkText := func(line int, text string) {
		for _, m := range configMap.FindAllString(text, -1) {
			// The chart creates one ConfigMap, a Grafana dashboard.
			if !strings.HasSuffix(m, "-dashboard") {
				report(line, m+": Muto reads no such ConfigMap")
			}
		}
	}
	blocks, prose := splitFences(markdown)
	for _, block := range blocks {
		toolCall := strings.Contains(strings.Join(block.body, "\n"), "tools/call")
		for i, line := range block.body {
			checkText(block.line+i, line)
			switch block.lang {
			case "", "bash", "sh", "shell", "console", "zsh":
				checkCommand(block.line+i, line)
			}
			if !toolCall {
				continue
			}
			for _, m := range toolName.FindAllStringSubmatch(line, -1) {
				if !tools[m[1]] {
					report(block.line+i, m[1]+": no such MCP tool")
				}
			}
		}
	}
	for line, text := range prose {
		checkText(line, text)
		for _, m := range inlineCode.FindAllStringSubmatch(text, -1) {
			checkCommand(line, m[1])
			if inlineTool.MatchString(m[1]) && !tools[m[1]] {
				report(line, m[1]+": no such MCP tool")
			}
		}
	}
	slices.SortFunc(problems, func(a, b problem) int { return cmp.Compare(a.line, b.line) })
	return problems
}

// checkGoSnippets parses the Go blocks that are whole files, not fragments or
// lists of package clauses. A block that starts with its file name may have its
// func main in another file.
func checkGoSnippets(markdown string) []problem {
	var problems []problem
	blocks, _ := splitFences(markdown)
	for _, block := range blocks {
		source := strings.Join(block.body, "\n")
		if block.lang != "go" || len(packageClause.FindAllString(source, -1)) != 1 ||
			!strings.HasPrefix(stripGoHeader(source), "package ") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), "", source, 0)
		if err != nil {
			problems = append(problems, problem{block.line, "Go file does not parse: " + err.Error()})
			continue
		}
		hasMain := slices.ContainsFunc(file.Decls, func(d ast.Decl) bool {
			f, ok := d.(*ast.FuncDecl)
			return ok && f.Recv == nil && f.Name.Name == "main"
		})
		if file.Name.Name == "main" && !hasMain && !fileName.MatchString(source) {
			problems = append(problems, problem{block.line, "package main without func main"})
		}
	}
	return problems
}

// stripGoHeader removes the blank and comment lines before the package clause.
func stripGoHeader(source string) string {
	lines := strings.Split(source, "\n")
	for len(lines) > 0 && (strings.TrimSpace(lines[0]) == "" || strings.HasPrefix(lines[0], "//")) {
		lines = lines[1:]
	}
	return strings.Join(lines, "\n")
}

// checkLinks reports relative links to missing files; file is root-relative.
func checkLinks(file, markdown string, exists func(string) bool) []problem {
	var problems []problem
	_, prose := splitFences(markdown)
	for line, text := range prose {
		for _, m := range mdLink.FindAllStringSubmatch(inlineCode.ReplaceAllString(text, ""), -1) {
			target, _, _ := strings.Cut(m[1], "#")
			target, _, _ = strings.Cut(target, "?")
			if target == "" || strings.Contains(target, ":") {
				continue
			}
			resolved := path.Join(path.Dir(file), target)
			// Absolute links are relative to the documentation site.
			if strings.HasPrefix(target, "/") {
				resolved = path.Join("docs", target)
			}
			if !exists(resolved) {
				problems = append(problems, problem{line, m[1] + ": no such file"})
			}
		}
	}
	slices.SortFunc(problems, func(a, b problem) int { return cmp.Compare(a.line, b.line) })
	return problems
}

func TestDocsReferences(t *testing.T) {
	tools := map[string]bool{}
	for _, m := range definedTool.FindAllStringSubmatch(readRepoFile(t, "mcp/server/server.go"), -1) {
		tools[m[1]] = true
	}
	if len(tools) == 0 {
		t.Fatal("found no MCP tools")
	}
	for _, source := range repoFiles(t, func(p string) bool {
		return strings.HasPrefix(p, "cmd/") && strings.HasSuffix(p, ".go")
	}) {
		if strings.Contains(readRepoFile(t, source), "flag.Parse") {
			t.Fatalf("%s parses flags now; teach checkReferences which ones exist", source)
		}
	}
	exists := func(p string) bool {
		_, err := os.Stat(filepath.Join(repoRoot, p))
		return err == nil
	}
	for _, file := range repoFiles(t, func(p string) bool {
		return strings.HasSuffix(p, ".md") &&
			(isChecked(p) || strings.HasPrefix(p, "skills/") || strings.HasPrefix(p, "test/"))
	}) {
		content := readRepoFile(t, file)
		problems := checkReferences(content, tools)
		problems = append(problems, checkGoSnippets(content)...)
		problems = append(problems, checkLinks(file, content, exists)...)
		for _, p := range problems {
			t.Errorf("%s:%d: %s", file, p.line, p.msg)
		}
	}
}

func lines(problems []problem) []int {
	var got []int
	for _, p := range problems {
		got = append(got, p.line)
	}
	return got
}

func TestCheckReferences(t *testing.T) {
	block := func(lang, body string) string { return "```" + lang + "\n" + body + "\n```\n" }
	call := func(name string) string {
		return block("json", `{"method": "tools/call", "params": {"name": "`+name+`"}}`)
	}
	tests := []struct {
		name     string
		markdown string
		want     []int
	}{
		{"cf command", block("bash", "cf push app\ncf target -o o && cf logs app"), nil},
		{"invented cf command", block("bash", "cf export-config"), []int{2}},
		{"invented cf command inline", "Run `cf export-config`.\n", []int{1}},
		{"cf in prose", "The cf foundation.\n", nil},
		{"flag", block("bash", "./bin/muto-operator -memprofile=m.out"), []int{2}},
		{"flag with go run", block("bash", "go run ./cmd/muto-mcp --port 1"), []int{2}},
		{"flag of another tool", block("bash", "kubectl logs deploy/muto-operator -f\ncf logs muto-operator --recent\ngo test -memprofile m ./..."), nil},
		{"ConfigMap", "Edit the `muto-config` ConfigMap.\n", []int{1}},
		{"ConfigMap command", block("bash", "kubectl get configmap muto-settings"), []int{2}},
		{"known tool", call("get_job_status"), nil},
		{"invented tool", call("delete_tenant"), []int{2}},
		{"known tool inline", "Call `get_job_status`.\n", nil},
		{"invented tool inline", "Call `list_jobs`.\n", []int{1}},
		{"field name inline", "Set `tenant_id` and `job_id`.\n", nil},
		{"dashboard ConfigMap", block("bash", "kubectl get configmap muto-operator-dashboard"), nil},
		{"cf after variables and wrappers", block("bash",
			"CF_TRACE=true cf export-config\nsudo cf export-config\n- run: cf export-config"), []int{2, 3, 4}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := checkReferences(tt.markdown, map[string]bool{"get_job_status": true})
			if !slices.Equal(lines(got), tt.want) {
				t.Errorf("checkReferences() = %+v, want lines %v", got, tt.want)
			}
		})
	}
}

func TestCheckGoSnippets(t *testing.T) {
	block := func(body string) string { return "```go\n" + body + "\n```\n" }
	tests := []struct {
		name     string
		markdown string
		want     []int
	}{
		{"fragment", block("x := foo("), nil},
		{"file", block("// a.go\npackage a\n\nfunc F() {}"), nil},
		{"syntax error", block("package a\nfunc F( {"), []int{2}},
		{"main without main", block("package main\nfunc F() {}"), []int{2}},
		{"one file of a command", block("// cmd/a/b.go\npackage main\nfunc F() {}"), nil},
		{"package names", block("package a // Good\npackage B // Bad"), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := checkGoSnippets(tt.markdown); !slices.Equal(lines(got), tt.want) {
				t.Errorf("checkGoSnippets() = %+v, want lines %v", got, tt.want)
			}
		})
	}
}

func TestCheckLinks(t *testing.T) {
	exists := func(p string) bool { return p == "docs/a.md" || p == "README.md" }
	tests := []struct {
		name     string
		markdown string
		want     []int
	}{
		{"relative", "[a](a.md#x) [r](../README.md) [s](/a.md)\n", nil},
		{"external and anchor", "[a](https://example.com/x) [b](#x) [m](mailto:a@example.com)\n", nil},
		{"code", "`[a](nope.md)`\n", nil},
		{"missing", "[a](nope.md)\n", []int{1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := checkLinks("docs/b.md", tt.markdown, exists); !slices.Equal(lines(got), tt.want) {
				t.Errorf("checkLinks() = %+v, want lines %v", got, tt.want)
			}
		})
	}
}
