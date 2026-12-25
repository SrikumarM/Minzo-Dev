// SPDX-License-Identifier: Apache-2.0

// Package parity checks that each task has an input for every option of the module it copies.
// The option lists are the .txt files in builtin/, windows/ and iis/; see README.md.
package parity

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// existingAtStart is how many listed tasks existed when the lists were written (the Bump tasks).
// Fewer found means the task folders are not visible or a task name is misspelt.
const existingAtStart = 35

var (
	optionName = regexp.MustCompile(`^[a-z][A-Za-z0-9]*$`)
	taskName   = regexp.MustCompile(`^(Linux|Win|Play)[A-Z][A-Za-z0-9]*$`)
	// taskPrefix is the task name prefix each list folder allows.
	taskPrefix = map[string][]string{"builtin": {"Linux", "Play"}, "windows": {"Win", "Play"}, "iis": {"WinIis"}}
)

// list is one parsed .txt file.
type list struct {
	task    string
	options []string          // in file order
	skip    map[string]string // option -> reason
}

// parseList reads one list file. Blank lines and lines starting with # are ignored.
func parseList(text string) (list, error) {
	l := list{skip: map[string]string{}}
	seen := map[string]bool{}
	sc := bufio.NewScanner(strings.NewReader(text))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if l.task == "" {
			name, ok := strings.CutPrefix(line, "task:")
			name = strings.TrimSpace(name)
			if !ok || !taskName.MatchString(name) {
				return l, fmt.Errorf("line %d: the first line must be task: <TaskName>, got %q", n, line)
			}
			l.task = name
			continue
		}
		opt, reason, hasSkip := strings.Cut(line, " skip:")
		opt, reason = strings.TrimSpace(opt), strings.TrimSpace(reason)
		switch {
		case strings.HasPrefix(line, "task:"):
			return l, fmt.Errorf("line %d: a second task line", n)
		case !optionName.MatchString(opt):
			return l, fmt.Errorf("line %d: %q is not a camelCase option name", n, opt)
		case seen[opt]:
			return l, fmt.Errorf("line %d: option %s is listed twice", n, opt)
		case hasSkip && reason == "":
			return l, fmt.Errorf("line %d: skip needs a reason", n)
		}
		seen[opt] = true
		l.options = append(l.options, opt)
		if hasSkip {
			l.skip[opt] = reason
		}
	}
	if l.task == "" {
		return l, fmt.Errorf("no task line")
	}
	return l, sc.Err()
}

// inputNames returns the input names of a task.yaml: the "  - name: x" lines under the top-level inputs: key.
// shortcut: a line scan, not a YAML parser (go.mod has none); it relies on the layout every task.yaml uses.
func inputNames(yaml string) map[string]bool {
	names := map[string]bool{}
	in := false
	for _, raw := range strings.Split(yaml, "\n") {
		raw = strings.TrimRight(raw, "\r")
		if raw != "" && raw[0] != ' ' && raw[0] != '#' && raw[0] != '-' {
			in = strings.HasPrefix(raw, "inputs:")
			continue
		}
		if name, ok := strings.CutPrefix(raw, "  - name: "); in && ok {
			names[strings.Trim(strings.TrimSpace(name), `'"`)] = true
		}
	}
	return names
}

// missing returns the options that are neither an input nor skipped.
func missing(l list, inputs map[string]bool) []string {
	var out []string
	for _, o := range l.options {
		if _, skipped := l.skip[o]; !skipped && !inputs[o] {
			out = append(out, o)
		}
	}
	return out
}

func TestParity(t *testing.T) {
	for _, dir := range []string{"../linux", "../windows"} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("task folder %s not found: %v", dir, err)
		}
	}
	files, err := filepath.Glob("*/*.txt")
	if err != nil || len(files) == 0 {
		t.Fatalf("no list files found: %v", err)
	}
	sort.Strings(files)
	found, gaps := 0, 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		l, err := parseList(string(data))
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		folder := filepath.Dir(f)
		if !hasAnyPrefix(l.task, taskPrefix[folder]) {
			t.Errorf("%s: task %s does not belong in folder %s", f, l.task, folder)
			continue
		}
		var yaml []byte
		for _, root := range []string{"../linux", "../windows", "../common"} {
			if yaml, err = os.ReadFile(filepath.Join(root, l.task, "task.yaml")); err == nil {
				break
			}
		}
		if yaml == nil {
			t.Logf("%s: task %s not built yet", f, l.task)
			continue
		}
		found++
		if m := missing(l, inputNames(string(yaml))); len(m) > 0 {
			gaps += len(m)
			t.Errorf("%s: %s lacks %d of %d options: %s", f, l.task, len(m), len(l.options), strings.Join(m, " "))
		}
	}
	t.Logf("%d list files, %d tasks found, %d missing options in all", len(files), found, gaps)
	if found < existingAtStart {
		t.Errorf("found %d tasks, want at least %d: a task name in a list is misspelt or the task folders moved", found, existingAtStart)
	}
}

// badPlain returns the lines of a task.yaml whose unquoted value holds ": ", " #" or ends in ":".
// YAML reads those as a new key or a comment, and the server refuses or cuts the help text.
// shortcut: a line scan (go.mod has no YAML parser); the import is the real check.
func badPlain(yaml string) []int {
	var bad []int
	block := -1 // indent of the key whose | or > block is being read; -1 when none
	for n, raw := range strings.Split(yaml, "\n") {
		raw = strings.TrimRight(raw, "\r")
		line := strings.TrimLeft(raw, " ")
		indent := len(raw) - len(line)
		if block >= 0 && (line == "" || indent > block) {
			continue
		}
		block = -1
		line = strings.TrimPrefix(line, "- ")
		if line == "" || line[0] == '#' {
			continue
		}
		_, v, ok := strings.Cut(line, ": ")
		v = strings.TrimSpace(v)
		if !ok || v == "" {
			continue
		}
		switch v[0] {
		case '|', '>':
			block = indent
			continue
		case '\'', '"', '[', '{':
			continue
		}
		if strings.Contains(v, ": ") || strings.Contains(v, " #") || strings.HasSuffix(v, ":") {
			bad = append(bad, n+1)
		}
	}
	return bad
}

func TestTaskYamlPlainValues(t *testing.T) {
	files, _ := filepath.Glob("../*/*/task.yaml")
	if len(files) < existingAtStart {
		t.Fatalf("found %d task.yaml files, want at least %d", len(files), existingAtStart)
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if bad := badPlain(string(data)); len(bad) > 0 {
			t.Errorf("%s: lines %v hold \": \" or \" #\" unquoted; put the value in single quotes", f, bad)
		}
	}
	for text, want := range map[string]int{
		"  helpMarkDown: Letters and : _ -.\n":          1,
		"  helpMarkDown: marked #mz:x here\n":           1,
		"  helpMarkDown: 'Z: is fine'\n":                0,
		"  label: a: b\n":                               1,
		"description: |\n  a: b\n  c # d\nname: x\n":    0,
		"  - name: path\n    helpMarkDown: The path.\n": 0,
	} {
		if got := len(badPlain(text)); got != want {
			t.Errorf("badPlain(%q) found %d, want %d", text, got, want)
		}
	}
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func TestParseList(t *testing.T) {
	good := "# SPDX-License-Identifier: Apache-2.0\r\n\r\ntask: LinuxCopy\r\ndest\r\ndecrypt skip: no vault\r\n"
	l, err := parseList(good)
	if err != nil || l.task != "LinuxCopy" || len(l.options) != 2 || l.skip["decrypt"] != "no vault" {
		t.Fatalf("parseList(good) = %+v, %v", l, err)
	}
	for name, text := range map[string]string{
		"empty":         "",
		"comment only":  "# x\n",
		"no task first": "dest\ntask: LinuxCopy\n",
		"bad task":      "task: copy\n",
		"two tasks":     "task: LinuxCopy\ntask: LinuxFetch\n",
		"snake case":    "task: LinuxCopy\nremote_src\n",
		"twice":         "task: LinuxCopy\ndest\ndest\n",
		"empty reason":  "task: LinuxCopy\ndest skip:\n",
		"space in name": "task: LinuxCopy\nremote src\n",
	} {
		if _, err := parseList(text); err == nil {
			t.Errorf("%s: parseList(%q) gave no error", name, text)
		}
	}
}

func TestInputNamesAndMissing(t *testing.T) {
	yaml := "name: LinuxX\r\ninputs:\r\n  - name: path\r\n    type: string\r\n  - name: 'mode'\r\n" +
		"outputs:\r\n  - name: changed\r\nexecution:\r\n  process:\r\n    target: bin/task\r\n"
	in := inputNames(yaml)
	if len(in) != 2 || !in["path"] || !in["mode"] || in["changed"] {
		t.Fatalf("inputNames = %v, want path and mode only", in)
	}
	l := list{task: "LinuxX", options: []string{"path", "mode", "owner", "decrypt"}, skip: map[string]string{"decrypt": "no vault"}}
	if m := missing(l, in); len(m) != 1 || m[0] != "owner" {
		t.Fatalf("missing = %v, want [owner]", m)
	}
}
