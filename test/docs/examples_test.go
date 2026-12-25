// SPDX-License-Identifier: Apache-2.0

package docs_test

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const mutoAPIVersion = "muto.io/v1alpha1"

type problem struct {
	line int
	msg  string
}

// fence is a fenced code block; line is the line of its first body line.
type fence struct {
	lang     string
	line     int
	body     []string
	unclosed bool
}

var (
	fenceOpen     = regexp.MustCompile("^([ \t]*)(`{3,}|~{3,})[ \t]*\\{?\\.?([A-Za-z0-9_+-]*)")
	heredocStart  = regexp.MustCompile(`(?:^|[^<])<<-?[ \t]*\\?["']?([A-Za-z_]\w*)`)
	documentStart = regexp.MustCompile(`^---(\s|$)`)
	inlineCode    = regexp.MustCompile("`+([^`]+)`+")
	makeCommand   = regexp.MustCompile(`(?:^[ \t]*(?:(?:\$|-|run:|RUN)[ \t]+)*|&&|\|\||;|\||\$\()[ \t]*` +
		`(?:(?:sudo|time|[A-Za-z_]\w*=\S*)[ \t]+)*make[ \t]+`)
	shellWord  = regexp.MustCompile(`(?:[^\s"';&|()<>]|"[^"]*"|'[^']*')+|[;&|()<>]`)
	makeTarget = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]*$`)
	makeRule   = regexp.MustCompile(`(?m)^([A-Za-z0-9_-][A-Za-z0-9_.-]*):(?:[^=]|$)`)

	mutoVersion = regexp.MustCompile(`\bmuto\.io/v\d\w*`)
)

// openFence matches the opening line of a fenced code block: its indent, marker
// and language. A backtick later in the line makes it inline code, not a fence.
func openFence(line string) []string {
	open := fenceOpen.FindStringSubmatch(line)
	if open == nil || open[2][0] == '`' && strings.Contains(strings.TrimLeft(line, " \t`"), "```") {
		return nil
	}
	return open
}

// splitFences separates the fenced code blocks of a Markdown file, which may be
// indented under lists or admonitions, from its prose lines. An unclosed block
// ends where the next one with a language starts, so that it does not hide it.
func splitFences(markdown string) (blocks []fence, prose map[int]string) {
	prose = map[int]string{}
	lines := strings.Split(markdown, "\n")
	for i := 0; i < len(lines); i++ {
		open := openFence(lines[i])
		if open == nil {
			prose[i+1] = lines[i]
			continue
		}
		indent, marker := len(open[1]), open[2]
		block := fence{lang: strings.ToLower(open[3]), line: i + 2, unclosed: true}
		for i++; i < len(lines); i++ {
			end := strings.TrimSpace(lines[i])
			if strings.HasPrefix(end, marker) && strings.Trim(end, marker[:1]) == "" {
				block.unclosed = false
				break
			}
			if next := openFence(lines[i]); next != nil && next[3] != "" && strings.HasPrefix(next[2], marker) {
				i-- // The outer loop opens it.
				break
			}
			cut := 0
			for cut < indent && cut < len(lines[i]) && (lines[i][cut] == ' ' || lines[i][cut] == '\t') {
				cut++
			}
			block.body = append(block.body, lines[i][cut:])
		}
		blocks = append(blocks, block)
	}
	return blocks, prose
}

// checkExamples checks the Muto manifests in YAML blocks and shell heredocs
// against crds, which maps each kind to its spec schema. It also reports code
// blocks that are never closed.
func checkExamples(markdown string, crds map[string]map[string]any) []problem {
	var problems []problem
	blocks, _ := splitFences(markdown)
	for _, block := range blocks {
		if block.unclosed {
			problems = append(problems, problem{block.line - 1, "code block is never closed"})
		}
		switch block.lang {
		case "yaml", "yml":
			problems = append(problems, checkYAML(block.body, block.line, crds)...)
		case "", "bash", "sh", "shell", "console", "zsh":
		default:
			continue
		}
		for i := 0; i < len(block.body); i++ {
			start := heredocStart.FindStringSubmatch(block.body[i])
			if start == nil {
				continue
			}
			first := i + 1
			for i++; i < len(block.body) && strings.TrimSpace(block.body[i]) != start[1]; i++ {
			}
			problems = append(problems, checkYAML(block.body[first:i], block.line+first, crds)...)
		}
	}
	return problems
}

// checkYAML checks each document of a YAML stream whose first line is at
// firstLine. Documents are parsed one by one so that a broken one does not hide
// the others.
func checkYAML(lines []string, firstLine int, crds map[string]map[string]any) []problem {
	var problems []problem
	start := 0
	for i := 0; i <= len(lines); i++ {
		if i < len(lines) && (i == start || !documentStart.MatchString(lines[i])) {
			continue
		}
		text := strings.Join(lines[start:i], "\n")
		offset := firstLine + start - 1
		start = i

		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
			if strings.Contains(text, "muto.io") {
				problems = append(problems, problem{offset + 1, fmt.Sprintf("cannot parse Muto manifest: parse error: %v", err)})
			}
			continue
		}
		if len(doc.Content) > 0 {
			for _, p := range checkManifest(doc.Content[0], crds) {
				problems = append(problems, problem{offset + p.line, p.msg})
			}
		}
	}
	return problems
}

// checkManifest checks one document if its API group is Muto's.
func checkManifest(root *yaml.Node, crds map[string]map[string]any) []problem {
	fields := mappingFields(root)
	version := fields["apiVersion"]
	if version == nil {
		return nil
	}
	group, _, _ := strings.Cut(version.Value, "/")
	if group != "muto.io" && !strings.HasSuffix(group, ".muto.io") {
		return nil
	}
	var problems []problem
	if version.Value != mutoAPIVersion {
		problems = append(problems, problem{version.Line,
			fmt.Sprintf("apiVersion: %s is not %s", version.Value, mutoAPIVersion)})
	}
	kind := fields["kind"]
	if kind == nil {
		return append(problems, problem{version.Line, "kind: missing required field"})
	}
	schema, known := crds[kind.Value]
	if !known {
		return append(problems, problem{kind.Line, fmt.Sprintf("kind: unknown kind %s", kind.Value)})
	}
	if spec := fields["spec"]; spec != nil {
		problems = append(problems, checkValue("spec", spec, schema)...)
	}
	return problems
}

func mappingFields(node *yaml.Node) map[string]*yaml.Node {
	fields := map[string]*yaml.Node{}
	if node.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(node.Content); i += 2 {
			fields[node.Content[i].Value] = node.Content[i+1]
		}
	}
	return fields
}

// checkValue checks a node against the parts of an OpenAPI schema that the Muto
// CRDs use.
func checkValue(path string, node *yaml.Node, schema map[string]any) []problem {
	if node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	fail := func(format string, args ...any) []problem {
		return []problem{{node.Line, path + ": " + fmt.Sprintf(format, args...)}}
	}
	var problems []problem
	switch schema["type"] {
	case "object":
		if node.Kind != yaml.MappingNode {
			return fail("must be an object")
		}
		properties, _ := schema["properties"].(map[string]any)
		additional, _ := schema["additionalProperties"].(map[string]any)
		preserve, _ := schema["x-kubernetes-preserve-unknown-fields"].(bool)
		present := map[string]bool{}
		for i := 0; i+1 < len(node.Content); i += 2 {
			key, value := node.Content[i], node.Content[i+1]
			// A null value is the same as leaving the field out.
			if value.Tag == "!!null" {
				continue
			}
			present[key.Value] = true
			field, ok := properties[key.Value].(map[string]any)
			if !ok {
				field = additional
			}
			switch {
			case field != nil:
				problems = append(problems, checkValue(path+"."+key.Value, value, field)...)
			case !preserve:
				problems = append(problems, problem{key.Line, path + "." + key.Value + ": unknown field"})
			}
		}
		required, _ := schema["required"].([]any)
		for _, name := range required {
			if !present[fmt.Sprint(name)] {
				problems = append(problems, problem{node.Line, fmt.Sprintf("%s.%v: missing required field", path, name)})
			}
		}
		return problems
	case "array":
		if node.Kind != yaml.SequenceNode {
			return fail("must be a list")
		}
		if minItems, ok := schema["minItems"].(int); ok && len(node.Content) < minItems {
			return fail("needs at least %d item(s)", minItems)
		}
		items, _ := schema["items"].(map[string]any)
		for i, item := range node.Content {
			problems = append(problems, checkValue(fmt.Sprintf("%s[%d]", path, i), item, items)...)
		}
		return problems
	case "string":
		if node.Kind != yaml.ScalarNode || node.Tag != "!!str" && node.Tag != "!!timestamp" {
			return fail("must be a string")
		}
	case "integer":
		value, err := strconv.Atoi(node.Value)
		if node.Tag != "!!int" || err != nil {
			return fail("must be an integer")
		}
		if minimum, ok := schema["minimum"].(int); ok && value < minimum {
			return fail("%d is below the minimum %d", value, minimum)
		}
	case "boolean":
		if node.Tag != "!!bool" {
			return fail("must be true or false")
		}
	}
	if enum, ok := schema["enum"].([]any); ok {
		if !slices.ContainsFunc(enum, func(v any) bool { return fmt.Sprint(v) == node.Value }) {
			return fail("%q is not one of %v", node.Value, enum)
		}
	}
	return problems
}

// checkVersions reports every mention of an API version that Muto does not
// serve, including those in prose and in blocks that checkExamples skips.
func checkVersions(text string) []problem {
	var problems []problem
	for i, line := range strings.Split(text, "\n") {
		for _, version := range mutoVersion.FindAllString(line, -1) {
			if version != mutoAPIVersion {
				problems = append(problems, problem{i + 1, fmt.Sprintf("%s: Muto serves only %s", version, mutoAPIVersion)})
			}
		}
	}
	return problems
}

// checkMakeTargets reports make commands, in code blocks and inline code, that
// name a target the Makefile does not have.
func checkMakeTargets(markdown string, targets map[string]bool) []problem {
	var problems []problem
	check := func(line int, code string) {
		code = stripComment(code)
		for _, m := range makeCommand.FindAllStringIndex(code, -1) {
			for _, word := range shellWord.FindAllString(code[m[1]:], -1) {
				// -C and -f select another Makefile.
				if strings.ContainsAny(word[:1], ";&|()<>") || word == "-C" || word == "-f" {
					break
				}
				if makeTarget.MatchString(word) && !targets[word] {
					problems = append(problems, problem{line, "make " + word + ": no such target in the Makefile"})
				}
			}
		}
	}
	blocks, prose := splitFences(markdown)
	for _, block := range blocks {
		for i, line := range block.body {
			check(block.line+i, line)
		}
	}
	for line, text := range prose {
		for _, m := range inlineCode.FindAllStringSubmatch(text, -1) {
			check(line, m[1])
		}
	}
	slices.SortFunc(problems, func(a, b problem) int { return cmp.Compare(a.line, b.line) })
	return problems
}

// stripComment removes an unquoted shell comment.
func stripComment(line string) string {
	var quote rune
	previous := ' '
	for i, r := range line {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
		case r == '#' && (previous == ' ' || previous == '\t'):
			return line[:i]
		}
		previous = r
	}
	return line
}

// crdSchemas returns the spec schema of each kind in deploy/crds.
func crdSchemas(t *testing.T) map[string]map[string]any {
	t.Helper()
	crds := map[string]map[string]any{}
	for _, path := range repoFiles(t, func(path string) bool {
		return strings.HasPrefix(path, "deploy/crds/") && strings.HasSuffix(path, ".yaml")
	}) {
		var crd struct {
			Spec struct {
				Names    struct{ Kind string }
				Versions []struct {
					Name   string
					Schema struct {
						OpenAPIV3Schema struct {
							Properties map[string]map[string]any
						} `yaml:"openAPIV3Schema"`
					}
				}
			}
		}
		if err := yaml.Unmarshal([]byte(readRepoFile(t, path)), &crd); err != nil {
			t.Fatalf("parsing %s: %v", path, err)
		}
		for _, v := range crd.Spec.Versions {
			if spec := v.Schema.OpenAPIV3Schema.Properties["spec"]; spec != nil && strings.HasSuffix(mutoAPIVersion, "/"+v.Name) {
				crds[crd.Spec.Names.Kind] = spec
			}
		}
	}
	return crds
}

func TestDocsExamplesAndMakeTargets(t *testing.T) {
	crds := crdSchemas(t)
	targets := map[string]bool{}
	for _, m := range makeRule.FindAllStringSubmatch(readRepoFile(t, "Makefile"), -1) {
		targets[m[1]] = true
	}
	docs := repoFiles(t, func(path string) bool {
		return isChecked(path) || strings.HasPrefix(path, "skills/") && strings.HasSuffix(path, ".md")
	})
	if len(crds) == 0 || len(targets) == 0 || len(docs) == 0 {
		t.Fatalf("found %d CRDs, %d make targets and %d documentation files; is %s the repository root?",
			len(crds), len(targets), len(docs), repoRoot)
	}
	for _, path := range docs {
		content := readRepoFile(t, path)
		problems := checkVersions(content)
		if strings.HasSuffix(path, ".md") {
			problems = append(problems, checkExamples(content, crds)...)
			problems = append(problems, checkMakeTargets(content, targets)...)
		} else {
			problems = append(problems, checkYAML(strings.Split(content, "\n"), 1, crds)...)
		}
		for _, p := range problems {
			t.Errorf("%s:%d: %s", path, p.line, p.msg)
		}
	}
}

const fixtureSchema = `
AgentJob:
  type: object
  required: [tenantRef, agents]
  properties:
    tenantRef: {type: string}
    trigger:
      type: object
      properties:
        type: {type: string, enum: [event, cron, manual]}
    agents:
      type: array
      minItems: 1
      items:
        type: object
        required: [role]
        properties:
          role: {type: string}
          command: {type: string}
          maxReplicas: {type: integer, minimum: 1}
    labels:
      type: object
      additionalProperties: {type: string}
    extra:
      type: object
      x-kubernetes-preserve-unknown-fields: true
`

func TestCheckExamples(t *testing.T) {
	var crds map[string]map[string]any
	if err := yaml.Unmarshal([]byte(fixtureSchema), &crds); err != nil {
		t.Fatalf("fixture schema: %v", err)
	}

	const header = "apiVersion: muto.io/v1alpha1\nkind: AgentJob\n"
	const valid = header + "spec:\n  tenantRef: acme\n  agents:\n    - role: worker\n"
	block := func(body string) string { return "```yaml\n" + body + "```\n" }
	bad := strings.Replace(valid, "v1alpha1", "v1", 1)

	// want.field is a substring the message must contain.
	type want struct {
		line  int
		field string
	}
	tests := []struct {
		name     string
		markdown string
		want     []want
	}{
		{"valid", block(valid + "  trigger: {type: manual}\n  labels: {a: b}\n  extra: {any: 1}\n"), nil},
		{"apiVersion", block(bad), []want{{2, "apiVersion"}}},
		{"unknown kind", block("apiVersion: muto.io/v1alpha1\nkind: ReconcilerConfig\n"), []want{{3, "ReconcilerConfig"}}},
		{"missing kind", block("# A job\napiVersion: muto.io/v1alpha1\nspec:\n  tenantRef: acme\n"), []want{{3, "kind"}}},
		{"unknown field", block(valid + "  priority: 1\n"), []want{{8, "spec.priority"}}},
		{"missing required", block(header + "spec:\n  agents:\n    - role: worker\n"), []want{{5, "spec.tenantRef"}}},
		{"bad enum", block(valid + "  trigger:\n    type: webhook\n"), []want{{9, "spec.trigger.type"}}},
		{"list for string", block(valid + "      command: [run, me]\n"), []want{{8, "spec.agents[0].command"}}},
		{"below minimum", block(valid + "      maxReplicas: 0\n"), []want{{8, "spec.agents[0].maxReplicas"}}},
		{"under minItems", block(header + "spec:\n  tenantRef: acme\n  agents: []\n"), []want{{6, "spec.agents"}}},
		{"bad map value", block(valid + "  labels: {a: 1}\n"), []want{{8, "spec.labels.a"}}},
		{"unparsable Muto", block("apiVersion: muto.io/v1alpha1\n  kind: : AgentJob\n"), []want{{2, "parse"}}},
		{"unparsable other", block("a: b\n  c: : d\n"), nil},
		{"not Muto", block("apiVersion: apps/v1\nkind: Deployment\nspec:\n  replicas: 1\n"), nil},
		{"second document", block(valid + "---\n" + bad), []want{{9, "apiVersion"}}},
		{"indented block", "1. Apply:\n\n    ```yaml\n    " +
			strings.ReplaceAll(strings.TrimSuffix(bad, "\n"), "\n", "\n    ") + "\n    ```\n", []want{{4, "apiVersion"}}},
		{"title after language", "```yaml title=\"x.yaml\"\n" + bad + "```\n", []want{{2, "apiVersion"}}},
		{"heredoc", "```bash\nkubectl apply -f - <<'EOF'\n" + bad + "EOF\n```\n", []want{{3, "apiVersion"}}},
		{"heredoc before pipe", "```bash\ncat << 'YAML' | kubectl apply -f -\n" + bad + "YAML\necho done\n```\n", []want{{3, "apiVersion"}}},
		{"other language", "```go\n" + bad + "```\n", nil},
		{"unclosed at the end", "Text\n\n```bash\necho hi\n", []want{{3, "never closed"}}},
		{"unclosed before another block", "```bash\necho hi\n\nThen:\n\n" + block(bad), []want{{1, "never closed"}, {7, "apiVersion"}}},
		{"unclosed before an indented block", "~~~go\nx()\n\n  ~~~yaml\n  apiVersion: muto.io/v1\n  ~~~\n",
			[]want{{1, "never closed"}, {5, "apiVersion"}, {5, "kind"}}},
		{"longer outer fence", "````markdown\n" + block(bad) + "````\n", nil},
		{"other fence inside", "~~~markdown\n" + block(bad) + "~~~\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := checkExamples(tt.markdown, crds)
			if !slices.EqualFunc(got, tt.want, func(p problem, w want) bool {
				return p.line == w.line && strings.Contains(p.msg, w.field)
			}) {
				t.Errorf("checkExamples() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestCheckVersions(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []int
	}{
		{"served version", "Use `muto.io/v1alpha1`.\n", nil},
		{"prose", "Jobs are\n`muto.io/v1` objects.\n", []int{2}},
		{"other language", "```python\njob = {\"apiVersion\": \"muto.io/v1\"}\n```\n", []int{2}},
		{"API path", "/apis/muto.io/v1beta1/tenants\n", []int{1}},
		{"longer version", "muto.io/v1alpha10\n", []int{1}},
		{"two on a line", "muto.io/v1alpha1, muto.io/v2 and muto.io/v3\n", []int{1, 1}},
		{"label", "muto.io/tenant and github.com/muto-io/muto/v2\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := checkVersions(tt.text)
			if !slices.EqualFunc(got, tt.want, func(p problem, line int) bool { return p.line == line }) {
				t.Errorf("checkVersions() = %+v, want lines %v", got, tt.want)
			}
		})
	}
}

func TestCheckMakeTargets(t *testing.T) {
	targets := map[string]bool{"build": true, "docker-build": true}
	block := func(body string) string { return "```bash\n" + body + "\n```\n" }
	tests := []struct {
		name     string
		markdown string
		want     []int
	}{
		{"prose", "Please make sure it works.\n", nil},
		{"inline", "Run `make test`.\n", []int{1}},
		{"known", block("make build\nmake docker-build IMG=x"), nil},
		{"after cd", block("cd d && make nope"), []int{2}},
		{"after prompt", block("$ make nope"), []int{2}},
		{"comment", block("# make sure it is up\nmake build # then make sure"), nil},
		{"second target", block("make build nope"), []int{2}},
		{"workflow step", block("- run: make nope"), []int{2}},
		{"flags and pipes", block("make -j4 build 2>&1 | tee log\nmake --version\nmake -C other all"), nil},
		{"words in output", block("Please make sure it works."), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := checkMakeTargets(tt.markdown, targets)
			if !slices.EqualFunc(got, tt.want, func(p problem, line int) bool { return p.line == line }) {
				t.Errorf("checkMakeTargets() = %+v, want lines %v", got, tt.want)
			}
		})
	}
}
