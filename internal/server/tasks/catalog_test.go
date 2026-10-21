// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func load(t *testing.T) *Catalog {
	t.Helper()
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestLoad(t *testing.T) {
	c := load(t)
	if len(c.tasks) != 167 {
		t.Errorf("catalogue has %d tasks, want 167", len(c.tasks))
	}
	tiers := map[string]int{}
	for _, task := range c.tasks {
		tiers[task.Tier]++
		if task.Tier == "T1" && (len(task.Pools) == 0 || task.Version == "") {
			t.Errorf("%s@%d: T1 task without pools or version", task.Name, task.Major)
		}
	}
	// docs/tasks/README.md
	want := map[string]int{"T1": 20, "T2": 24, "T3": 40, "Cloud": 40, "Svc": 11, "Gated": 6, "Dep": 26}
	for tier, n := range want {
		if tiers[tier] != n {
			t.Errorf("tier %s has %d tasks, want %d", tier, tiers[tier], n)
		}
	}
	if len(tiers) != len(want) {
		t.Errorf("tiers = %v, want only %v", tiers, want)
	}
}

func TestResolve(t *testing.T) {
	c := load(t)
	tests := []struct {
		ref, want, err string
	}{
		{"FileCopy@1", "FileCopy", ""},
		{"filecopy@1", "FileCopy", ""},
		{"Wait@1", "Wait", ""},
		{"CmdScript@1", "", "task 'CmdScript@1' is tier T3: task not implemented yet"},
		{"CopyFile@1", "", "unknown task 'CopyFile@1'; did you mean 'FileCopy@1'?"},
		{"FileCopy@2", "", "unknown task 'FileCopy@2'; did you mean 'FileCopy@1'?"},
		{"Kubernetes@1", "", "unknown task 'Kubernetes@1'"},
		{"FileCopy", "", "task 'FileCopy' needs a major version, such as 'FileCopy@1'"},
		{"filecopy@x", "", "task 'filecopy@x' needs a major version, such as 'FileCopy@1'"},
		{"FileCopy@0", "", "task 'FileCopy@0' needs a major version, such as 'FileCopy@1'"},
		{"Nope@", "", "task 'Nope@' needs a major version, such as 'Nope@1'"},
	}
	for _, tt := range tests {
		task, err := c.Resolve(tt.ref)
		switch {
		case tt.err != "":
			if err == nil || err.Error() != tt.err {
				t.Errorf("Resolve(%q) error = %v, want %q", tt.ref, err, tt.err)
			}
		case err != nil:
			t.Errorf("Resolve(%q): %v", tt.ref, err)
		case task.Name != tt.want:
			t.Errorf("Resolve(%q) = %s, want %s", tt.ref, task.Name, tt.want)
		}
	}
}

func TestAllowsPool(t *testing.T) {
	c := load(t)
	tests := []struct {
		ref           string
		agent, server bool
	}{
		{"Wait@1", false, true},
		{"CommandLine@1", true, false},
	}
	for _, tt := range tests {
		task, err := c.Resolve(tt.ref)
		if err != nil {
			t.Fatal(err)
		}
		if task.AllowsPool(false) != tt.agent || task.AllowsPool(true) != tt.server {
			t.Errorf("%s: AllowsPool(false), AllowsPool(true) = %v, %v; want %v, %v", tt.ref,
				task.AllowsPool(false), task.AllowsPool(true), tt.agent, tt.server)
		}
	}
}

// repoRoot returns the directory that holds go.mod, searching up from the test's directory.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

// TestExamples checks that every input a task step in examples/ sets is one its manifest knows.
// Template expressions are skipped: only the compiler can expand them.
func TestExamples(t *testing.T) {
	c := load(t)
	root := filepath.Join(repoRoot(t), "examples")
	steps := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "plugins" && filepath.Dir(path) == root {
			return filepath.SkipDir
		}
		if d.IsDir() || filepath.Ext(path) != ".yml" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var doc yaml.Node
		if err := yaml.Unmarshal(data, &doc); err != nil {
			t.Errorf("%s: %v", path, err)
			return nil
		}
		steps += checkSteps(t, c, path, &doc)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if steps == 0 {
		t.Error("found no task steps with inputs under examples/")
	}
}

// checkSteps checks every mapping with a task scalar and an inputs mapping under n, and returns
// how many it checked.
func checkSteps(t *testing.T, c *Catalog, path string, n *yaml.Node) int {
	steps := 0
	if n.Kind == yaml.MappingNode {
		var task, inputs *yaml.Node
		for i := 0; i+1 < len(n.Content); i += 2 {
			switch n.Content[i].Value {
			case "task":
				task = n.Content[i+1]
			case "inputs":
				inputs = n.Content[i+1]
			}
		}
		if task != nil && task.Kind == yaml.ScalarNode && inputs != nil && inputs.Kind == yaml.MappingNode &&
			!strings.Contains(task.Value, "${{") {
			steps++
			def, err := c.Resolve(task.Value)
			if err != nil {
				t.Errorf("%s:%d: %v", path, task.Line, err)
			} else {
				for i := 0; i < len(inputs.Content); i += 2 {
					k := inputs.Content[i]
					if !strings.HasPrefix(k.Value, "${{") && input(def.Inputs, k.Value) == nil {
						t.Errorf("%s:%d: task %s has no input '%s'", path, k.Line, task.Value, k.Value)
					}
				}
			}
		}
	}
	for _, child := range n.Content {
		steps += checkSteps(t, c, path, child)
	}
	return steps
}

// TestDocsInputs keeps each manifest in step with the Inputs table of its page in docs/tasks/.
func TestDocsInputs(t *testing.T) {
	c := load(t)
	for _, task := range c.tasks {
		if task.Tier != "T1" {
			continue
		}
		page := filepath.Join(repoRoot(t), "docs", "tasks", task.Name+".md")
		data, err := os.ReadFile(page)
		if err != nil {
			t.Error(err)
			continue
		}
		var doc, manifest []string
		for _, in := range task.Inputs {
			manifest = append(manifest, in.Name+" "+strings.Join(in.Aliases, ","))
		}
		for _, row := range inputRows(string(data)) {
			doc = append(doc, row[0]+" "+strings.Join(row[1:], ","))
		}
		if strings.Join(doc, "\n") != strings.Join(manifest, "\n") {
			t.Errorf("%s: manifest inputs differ from the docs page\nmanifest:\n%s\ndocs:\n%s", task.Name,
				strings.Join(manifest, "\n"), strings.Join(doc, "\n"))
		}
	}
}

// inputRows returns, for each row of the table under "## Inputs" whose header starts with
// "| Input | Aliases |", the input name followed by its aliases.
func inputRows(page string) [][]string {
	var rows [][]string
	section, table := false, false
	for line := range strings.Lines(page) {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "## "):
			section = line == "## Inputs"
			table = false
		case !section:
		case strings.HasPrefix(line, "| Input | Aliases |"):
			table = true
		case table && strings.HasPrefix(line, "|---"):
		case table && strings.HasPrefix(line, "|"):
			// Only the first two cells are read; later cells may hold '|' inside code spans.
			cells := strings.SplitN(line[1:], "|", 3)
			row := []string{strings.Trim(strings.TrimSpace(cells[0]), "`")}
			if aliases := strings.TrimSpace(cells[1]); aliases != "—" {
				for a := range strings.SplitSeq(aliases, ",") {
					row = append(row, strings.Trim(strings.TrimSpace(a), "`"))
				}
			}
			rows = append(rows, row)
		default:
			table = false
		}
	}
	return rows
}
