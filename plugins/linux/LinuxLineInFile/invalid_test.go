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
		{"absent without line or regexp", w("LINE", "", "STATE", "absent"), "line or regexp"},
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
