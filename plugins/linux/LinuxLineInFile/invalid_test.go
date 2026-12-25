// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// rootWant is the error for the path /: a folder on Linux, a path without a drive on Windows.
func rootWant() string {
	if runtime.GOOS == "windows" {
		return "absolute path"
	}
	return "is a directory"
}

// Every bad input fails before the file changes; the sandbox must stay as it was.
func TestInvalid(t *testing.T) {
	base := map[string]string{"PATH": "{dir}/f", "LINE": "x"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"path missing", w("PATH", ""), "path is required"},
		{"path spaces", w("PATH", "   "), "path is required"},
		{"path only a newline", w("PATH", "\n"), "path is required"},
		{"path relative", w("PATH", "f"), "absolute path"},
		{"path dot slash", w("PATH", "./f"), "absolute path"},
		{"path the working folder, relative", w("PATH", "."), "absolute path"},
		{"path dot dot", w("PATH", ".."), "absolute path"},
		{"path dot dot twice", w("PATH", "../.."), "absolute path"},
		{"path with a dot dot part", w("PATH", "{wd}/../../f"), "without .. parts"},
		{"path the root", w("PATH", "/"), rootWant()},
		{"path the working folder", w("PATH", "{wd}"), "{wd}"},
		{"path a folder", w("PATH", "{dir}/d"), "{dir}"},
		{"path too long", w("PATH", "{dir}/"+strings.Repeat("a", 300)), "aaaa"},
		{"path a missing file", w("PATH", "{dir}/nope"), "does not exist"},
		{"line missing", w("LINE", ""), "line is required"},
		{"line only a newline", w("LINE", "\n"), "line is required"},
		{"line only a CRLF", w("LINE", "\r\n"), "line is required"},
		{"line with a newline", w("LINE", "x\necho INJECTED"), "input line"},
		{"line with a CR", w("LINE", "x\ry"), "input line"},
		{"absent without line or regexp", w("LINE", "", "STATE", "absent"), "line, regexp or searchString"},
		{"regexp open group", w("REGEXP", "("), "input regexp"},
		{"regexp open class", w("REGEXP", "[a-"), "input regexp"},
		{"regexp bad repeat", w("REGEXP", "x{2,1}"), "input regexp"},
		{"regexp trailing backslash", w("REGEXP", `a\`), "input regexp"},
		{"regexp lookahead", w("REGEXP", "(?=a)"), "input regexp"},
		{"insertAfter invalid", w("INSERTAFTER", "("), "not valid"},
		{"insertBefore invalid", w("INSERTBEFORE", "[a-"), "not valid"},
		{"insertAfter and insertBefore", w("INSERTAFTER", "a", "INSERTBEFORE", "b"), "not both"},
		{"state unknown", w("STATE", "gone"), "input state"},
		{"create yes", w("CREATE", "yes"), "input create"},
		{"backup 1", w("BACKUP", "1"), "input backup"},
		{"searchString with a newline", w("SEARCHSTRING", "a\necho INJECTED"), "input searchString"},
		{"searchString with a CR", w("SEARCHSTRING", "a\rb"), "input searchString"},
		{"regexp and searchString", w("REGEXP", "^a", "SEARCHSTRING", "a"), "not both"},
		{"backrefs without regexp", w("BACKREFS", "true"), "regexp is required when backrefs"},
		{"backrefs with searchString", w("BACKREFS", "true", "SEARCHSTRING", "a"), "backrefs works with regexp"},
		{"backrefs yes", w("BACKREFS", "yes"), "input backrefs"},
		{"firstmatch 1", w("FIRSTMATCH", "1"), "input firstmatch"},
		{"firstmatch with a bad insertAfter", w("FIRSTMATCH", "true", "INSERTAFTER", "("), "not valid"},
		{"diff yes", w("DIFF", "yes"), "input diff"},
		{"unsafeWrites on", w("UNSAFEWRITES", "on"), "input unsafeWrites"},
		{"mode not octal", w("MODE", "999"), "input mode"},
		{"mode too big", w("MODE", "17777"), "input mode"},
		{"mode -1", w("MODE", "-1"), "input mode"},
		{"mode bad letter", w("MODE", "u+q"), "input mode"},
		{"mode no op", w("MODE", "u"), "input mode"},
		{"mode preserve", w("MODE", "preserve"), "input mode"},
		{"mode injection", w("MODE", "0644;echo INJECTED"), "input mode"},
		{"owner unknown", w("OWNER", "mz-no-such-user"), "owner"},
		{"owner injection", w("OWNER", "$(echo INJECTED)"), "owner"},
		{"group unknown", w("GROUP", "mz-no-such-group"), "group"},
		{"group dash", w("GROUP", "-x"), "group"},
		{"attributes bad letter", w("ATTRIBUTES", "+Q"), "input attributes"},
		{"attributes only a sign", w("ATTRIBUTES", "+"), "input attributes"},
		{"attributes injection", w("ATTRIBUTES", "i;echo INJECTED"), "input attributes"},
		{"seuser with a colon", w("SEUSER", "a:b"), "input seuser"},
		{"serole with a space", w("SEROLE", "object_r x"), "input serole"},
		{"setype with a newline", w("SETYPE", "etc_t\necho INJECTED"), "input setype"},
		{"selevel _default", w("SELEVEL", "_default"), "input selevel"},
		{"validate without %s", w("VALIDATE", "true"), "input validate"},
		{"validate starts with an option", w("VALIDATE", "-c %s"), "input validate"},
		{"validate missing program", w("VALIDATE", "mz-no-such-program %s"), "input validate"},
		{"validate with a tab", w("VALIDATE", "grep\t-q x %s"), "input validate"},
		{"validate shell syntax", w("VALIDATE", "x;echo INJECTED %s"), "input validate"},
		{"validate shell substitution", w("VALIDATE", "$(echo INJECTED) %s"), "input validate"},
	}
	cases = append(cases, negtest.Inject("PATH", base, "absolute path")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		if err := os.WriteFile(filepath.Join(dir, "f"), []byte("a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dir, "d"), 0o755); err != nil {
			t.Fatal(err)
		}
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r)
			return r.Changed, nil, err
		}
	})
}
