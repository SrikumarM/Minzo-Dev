// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before the script runs; the fake records every run.
func TestInvalid(t *testing.T) {
	base := map[string]string{"CMD": "s.sh"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"no script", w("CMD", ""), "input cmd is required"},
		{"cmd spaces", w("CMD", "  "), "input cmd is required"},
		{"cmd only a newline", w("CMD", "\n"), "input cmd is required"},
		{"cmd and freeForm", w("FREEFORM", "s.sh"), "not both"},
		{"cmd two lines", w("CMD", "s.sh\nx"), "input cmd must be one line"},
		{"freeForm two lines", w("CMD", "", "FREEFORM", "s.sh\rx"), "input freeForm must be one line"},
		{"cmd empty script", w("CMD", "'' a"), "input cmd holds no script"},
		{"cmd open quote", w("CMD", "s.sh 'a"), "input cmd: the command line has a '"},
		{"cmd ends with a backslash", w("CMD", `s.sh \`), "input cmd: the command line ends with a \\"},
		{"script missing", w("CMD", "nope.sh"), "input cmd: the script {wd}/nope.sh is not found"},
		{"script a folder", w("CMD", "{dir}"), "is not a file"},
		{"script the root", w("CMD", "/"), "is not a file"},
		{"script dot dot", w("CMD", "../s.sh"), "must not hold .. parts"},
		{"script a dot dot part", w("CMD", "{wd}/../b/s.sh"), "must not hold .. parts"},
		{"script an option", w("CMD", "-x"), "input cmd: the script {wd}/-x is not found"},
		{"script a relative #! line", w("CMD", "rel.sh"), "not an absolute path"},
		{"script names a missing interpreter", w("CMD", "gone.sh"), "the interpreter /mz/no/such/sh is not found"},
		{"executable relative", w("EXECUTABLE", "bin/sh"), "must be an absolute path"},
		{"executable with an option", w("EXECUTABLE", "/bin/sh -e"), "may hold only"},
		{"executable an option", w("EXECUTABLE", "-sh"), "starts with -"},
		{"executable dot dot", w("EXECUTABLE", "/bin/../bin/sh"), "without .. parts"},
		{"executable not found", w("EXECUTABLE", "mz-no-such-sh"), "input executable: the interpreter mz-no-such-sh is not found on PATH"},
		{"executable not executable", w("EXECUTABLE", "{wd}/s.sh"), "input executable: the interpreter {wd}/s.sh is not an executable file"},
		{"executable two lines", w("EXECUTABLE", "/bin/sh\nx"), "input executable must be one line"},
		{"chdir missing", w("CHDIR", "nope"), "input chdir: {wd}/nope is not a folder"},
		{"chdir a file", w("CHDIR", "s.sh"), "is not a folder"},
		{"chdir dot dot", w("CHDIR", ".."), "without .. parts"},
		{"chdir two lines", w("CHDIR", "/\n/"), "input chdir must be one line"},
		{"creates bad pattern", w("CREATES", "[a-"), "input creates is not a valid path pattern"},
		{"creates two lines", w("CREATES", "a\nb"), "input creates must be one line"},
		{"removes bad pattern", w("REMOVES", "["), "input removes is not a valid path pattern"},
		{"removes two lines", w("REMOVES", "a\nb"), "input removes must be one line"},
	}
	cases = append(cases, negtest.Inject("CMD", base, "input cmd")...)
	cases = append(cases, negtest.Inject("FREEFORM", map[string]string{}, "input freeForm")...)
	cases = append(cases, negtest.Inject("EXECUTABLE", base, "input executable")...)
	cases = append(cases, negtest.Inject("CHDIR", base, "input chdir")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		wd, _ := os.Getwd()
		for name, body := range map[string]string{"s.sh": "#!/bin/sh\necho x\n", "rel.sh": "#!sh\n", "gone.sh": "#!/mz/no/such/sh\n"} {
			if err := os.WriteFile(filepath.Join(wd, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		f := &fake{}
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, f.run)
			return r.Changed, f.calls, err
		}
	})
}
