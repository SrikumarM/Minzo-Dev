// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: reading the file and the fake's Get are the reads allowed; the files sit in a temp
// folder that is also the work folder, and must be left as they were.
func TestInvalidInputs(t *testing.T) {
	tmp := t.TempDir()
	t.Chdir(tmp)
	sep := string(os.PathSeparator)
	in := func(name string) string { return tmp + sep + name }
	os.WriteFile(in("conf.txt"), []byte("a=1\r\nb=2\r\n"), 0o644)
	os.WriteFile(in("utf16le.txt"), []byte{0xFF, 0xFE, 'a', 0, '\r', 0, '\n', 0}, 0o644)
	os.WriteFile(in("utf16be.txt"), []byte{0xFE, 0xFF, 0, 'a', 0, '\n'}, 0o644)
	os.WriteFile(in("nobom16.txt"), []byte{'a', 0, '=', 0, '1', 0}, 0o644)
	os.WriteFile(in("odd.txt"), []byte{'a', 0, 'b'}, 0o644)
	os.Mkdir(in("sub"), 0o755)
	conf := in("conf.txt")
	at := func(k, v string) map[string]string { return map[string]string{"path": conf, "line": "c=3", k: v} }
	cases := []checktest.Case{
		{"path missing", map[string]string{"line": "c=3"}, "path is required"},
		{"path spaces", map[string]string{"path": "   ", "line": "c=3"}, "path is required"},
		{"path newline only", map[string]string{"path": "\n", "line": "c=3"}, "path is required"},
		{"path relative", map[string]string{"path": "conf.txt", "line": "c=3"}, "the input path"},
		{"path dot dot", map[string]string{"path": in("sub" + sep + ".." + sep + "conf.txt"), "line": "c=3"}, "the input path"},
		{"path device", map[string]string{"path": in("CON"), "line": "c=3", "create": "true"}, "the input path"},
		{"path reserved", map[string]string{"path": in("a|b.txt"), "line": "c=3", "create": "true"}, "the input path"},
		{"path stream", map[string]string{"path": conf + ":s", "line": "c=3", "create": "true"}, "the input path"},
		{"path name too long", map[string]string{"path": in(strings.Repeat("n", 256)), "line": "c=3", "create": "true"}, "the input path"},
		{"path a folder", map[string]string{"path": in("sub"), "line": "c=3"}, "sub"},
		{"line missing", map[string]string{"path": conf}, "line is required"},
		{"line with a new line", at("line", "c=3\nd=4"), "the input line"},
		{"line with a carriage return", at("line", "c=3\rd=4"), "the input line"},
		{"absent without line or regexp", map[string]string{"path": conf, "state": "absent"}, "line or regexp"},
		{"regexp invalid", at("regexp", "(a"), "the input regexp"},
		{"insertAfter invalid", at("insertAfter", "[a"), `"[a"`},
		{"insertAfter and insertBefore", map[string]string{"path": conf, "line": "c=3", "insertAfter": "a", "insertBefore": "b"}, "not both"},
		{"state unknown", at("state", "gone"), "the input state"},
		{"newline unknown", at("newline", "mac"), "the input newline"},
		{"create yes", at("create", "yes"), "the input create"},
		{"backup 1", at("backup", "1"), "the input backup"},
		{"file missing", map[string]string{"path": in("none.txt"), "line": "c=3"}, "does not exist"},
		{"utf-16 le read as utf-8", map[string]string{"path": in("utf16le.txt"), "line": "c=3", "encoding": "utf-8"}, "UTF-16"},
		{"utf-16 be read as utf-16le", map[string]string{"path": in("utf16be.txt"), "line": "c=3", "encoding": "utf-16le"}, "UTF-16 BE"},
		{"utf-16 odd length", map[string]string{"path": in("odd.txt"), "line": "c=3", "encoding": "utf-16le"}, "odd number"},
		{"encoding unknown", at("encoding", "latin1"), "the input encoding"},
		{"encoding injection", at("encoding", "utf-8;echo INJECTED"), "the input encoding"},
		{"backrefs yes", at("backrefs", "yes"), "the input backrefs"},
		{"backrefs without regexp", at("backrefs", "true"), "the input regexp is required"},
		{"validate without %s", at("validate", "checker.exe"), "the input validate"},
		{"validate starting with -", at("validate", "-x %s"), "the input validate"},
		{"validate starting with %s", at("validate", "%s --check"), "the input validate"},
		{"validate with a new line", at("validate", "checker %s\nother %s"), "the input validate"},
		{"utf-16 without a bom", map[string]string{"path": in("nobom16.txt"), "state": "absent", "regexp": "a"}, "UTF-16"},
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		before := checktest.Snapshot(tmp)
		f := newFake()
		err := run(r, f)
		var changes []string
		if len(f.adds) > 0 {
			changes = append(changes, "attributes added")
		}
		if after := checktest.Snapshot(tmp); after != before {
			changes = append(changes, "files changed:\n"+after)
		}
		return changes, err
	})
	if b, _ := os.ReadFile(filepath.Join(tmp, "utf16le.txt")); len(b) != 8 {
		t.Errorf("the UTF-16 file changed: %v", b)
	}
}
