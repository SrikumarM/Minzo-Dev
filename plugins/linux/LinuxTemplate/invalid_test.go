// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// sandbox makes the files the cases point at: a template t.j2, a broken one, a folder d and a file.
func sandbox(t *testing.T, dir string) {
	t.Helper()
	for p, data := range map[string]string{"t.j2": "{{ x | default('a') }}\n", "bad.j2": "{% if %}", "d/x": "a\n", "file": "a\n"} {
		p = filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// Every bad input fails before anything is written; the sandbox must stay as it was.
func TestInvalid(t *testing.T) {
	linuxOnly(t)
	base := map[string]string{"SRC": "{dir}/t.j2", "DEST": "{dir}/out"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"src missing", w("SRC", ""), "src is required"},
		{"src spaces", w("SRC", "   "), "src is required"},
		{"src only newlines", w("SRC", "\n\r\n"), "src is required"},
		{"src not there", w("SRC", "{dir}/nope.j2"), "does not exist"},
		{"src relative not there", w("SRC", "t.j2"), "does not exist"},
		{"src dot dot", w("SRC", "../../t.j2"), "without .. parts"},
		{"src with a dot dot part", w("SRC", "{dir}/d/../t.j2"), "without .. parts"},
		{"src a folder", w("SRC", "{dir}/d"), "not a file"},
		{"src the root", w("SRC", "/"), "not a file"},
		{"src a device", w("SRC", "/dev/null"), "not a file"},
		{"src a tab inside", w("SRC", "{dir}/t\t.j2"), "control character"},
		{"src a broken template", w("SRC", "{dir}/bad.j2"), "line 1"},
		{"dest missing", w("DEST", ""), "dest is required"},
		{"dest spaces", w("DEST", "  \t "), "dest is required"},
		{"dest dot dot", w("DEST", ".."), "without .. parts"},
		{"dest with a dot dot part", w("DEST", "{dir}/d/../out"), "without .. parts"},
		{"dest the root", w("DEST", "/"), "must name a file"},
		{"dest a folder", w("DEST", "{dir}/d"), "is a folder"},
		{"dest ends with a slash", w("DEST", "{dir}/new/"), "must name a file"},
		{"dest folder missing", w("DEST", "{dir}/nope/out"), "does not exist"},
		{"dest folder is a file", w("DEST", "{dir}/file/out"), "does not exist"},
		{"dest a newline inside", w("DEST", "{dir}/o\nut"), "control character"},
		{"variables a list", w("VARIABLES", "- a\n- b"), "input variables must be a mapping"},
		{"variables a scalar", w("VARIABLES", "hello"), "input variables must be a mapping"},
		{"variables bad YAML", w("VARIABLES", "a: [1, 2"), "input variables"},
		{"variables bad JSON", w("VARIABLES", `{"a": 1`), "input variables"},
		{"variables duplicate key", w("VARIABLES", "a: 1\na: 2"), "input variables"},
		{"variables tab indent", w("VARIABLES", "a:\n\tb: 1"), "input variables"},
		{"variables key vars", w("VARIABLES", "vars: 1"), "key vars"},
		{"newlineSequence LF word", w("NEWLINESEQUENCE", "LF"), "input newlineSequence"},
		{"newlineSequence \\n\\n", w("NEWLINESEQUENCE", `\n\n`), "input newlineSequence"},
		{"outputEncoding latin-1", w("OUTPUTENCODING", "latin-1"), "input outputEncoding"},
		{"outputEncoding utf-8-sig", w("OUTPUTENCODING", "utf-8-sig"), "input outputEncoding"},
		{"blockStartString as variableStartString", w("BLOCKSTARTSTRING", "{{"), "delimiter"},
		{"commentStartString as blockStartString", w("COMMENTSTARTSTRING", "{%"), "delimiter"},
		{"blockStartString not UTF-8", w("BLOCKSTARTSTRING", "\xa9"), "input blockStartString"},
		{"variableEndString a newline", w("VARIABLEENDSTRING", "}\n}"), "input variableEndString"},
		{"trimBlocks yes", w("TRIMBLOCKS", "yes"), "input trimBlocks"},
		{"lstripBlocks 1", w("LSTRIPBLOCKS", "1"), "input lstripBlocks"},
		{"force 1", w("FORCE", "1"), "input force"},
		{"backup yes", w("BACKUP", "yes"), "input backup"},
		{"follow on", w("FOLLOW", "on"), "input follow"},
		{"unsafeWrites 0", w("UNSAFEWRITES", "0"), "input unsafeWrites"},
		{"diff y", w("DIFF", "y"), "input diff"},
		{"mode abc", w("MODE", "abc"), "input mode"},
		{"mode 999", w("MODE", "999"), "input mode"},
		{"mode 77777", w("MODE", "77777"), "input mode"},
		{"mode huge", w("MODE", strings.Repeat("7", 30)), "input mode"},
		{"mode who only", w("MODE", "u"), "input mode"},
		{"owner unknown", w("OWNER", "nosuchuser_mz"), "owner"},
		{"owner -1", w("OWNER", "-1"), "owner"},
		{"group unknown", w("GROUP", "nosuchgroup_mz"), "group"},
		{"attributes bad letter", w("ATTRIBUTES", "+q"), "input attributes"},
		{"setype _default", w("SETYPE", "_default"), "_default"},
		{"seuser with a colon", w("SEUSER", "a:b"), "input seuser"},
		{"validate without %s", w("VALIDATE", "true"), "input validate"},
		{"validate an option first", w("VALIDATE", "-c %s"), "input validate"},
		{"validate unknown program", w("VALIDATE", "nosuchprogram_mz %s"), "input validate"},
	}
	for _, in := range []struct{ name, want string }{
		{"SRC", "input src"}, {"DEST", "input dest"}, {"MODE", "input mode"}, {"OWNER", "owner"}, {"GROUP", "group"},
		{"VALIDATE", "input validate"}, {"ATTRIBUTES", "input attributes"}, {"SEUSER", "input seuser"},
		{"SEROLE", "input serole"}, {"SETYPE", "input setype"}, {"SELEVEL", "input selevel"},
		{"FORCE", "input force"}, {"TRIMBLOCKS", "input trimBlocks"}, {"OUTPUTENCODING", "input outputEncoding"},
		{"NEWLINESEQUENCE", "input newlineSequence"}, {"BLOCKSTARTSTRING", "input blockStartString"},
	} {
		for _, c := range negtest.Inject(in.name, base, in.want) {
			switch {
			// Valid on purpose: "-x" takes x away in a symbolic mode and in attributes.
			case (in.name == "MODE" || in.name == "ATTRIBUTES") && strings.HasSuffix(c.Name, " dash"),
				in.name == "MODE" && strings.HasSuffix(c.Name, "double dash"):
				continue
			// A delimiter may be any one-line text; only the line break is refused.
			case in.name == "BLOCKSTARTSTRING" && !strings.HasSuffix(c.Name, "newline"):
				continue
			// No shell sees dest, so a name with ; $ ` | & or quotes is a plain file name (TestPlainNames).
			case in.name == "DEST" && !strings.HasSuffix(c.Name, "dash") && !strings.HasSuffix(c.Name, "newline"):
				continue
			}
			cases = append(cases, c)
		}
	}
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		sandbox(t, dir)
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r)
			return r.Changed, nil, err
		}
	})
}
