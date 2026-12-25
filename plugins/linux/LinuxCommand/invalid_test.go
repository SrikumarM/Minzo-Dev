// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before the command runs; the fake records every run.
// Shell syntax in cmd is not an injection, as no shell runs it: the words go to the program as
// they are (TestRunsWithoutAShell), so here they fail only because no such program exists.
func TestInvalid(t *testing.T) {
	base := map[string]string{"CMD": "true"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"no command", w("CMD", ""), "input cmd is required"},
		{"cmd spaces", w("CMD", "   "), "input cmd is required"},
		{"cmd only a newline", w("CMD", "\n"), "input cmd is required"},
		{"argv only newlines", w("CMD", "", "ARGV", "\n \n\t\n"), "input cmd is required"},
		{"cmd and freeForm", w("FREEFORM", "true"), "not both"},
		{"cmd and argv", w("ARGV", "true"), "not both"},
		{"freeForm and argv", w("CMD", "", "FREEFORM", "true", "ARGV", "true"), "not both"},
		{"cmd two lines", w("CMD", "true\nfalse"), "input cmd must be one line"},
		{"cmd a carriage return", w("CMD", "true\rx"), "input cmd must be one line"},
		{"freeForm two lines", w("CMD", "", "FREEFORM", "a\nb"), "input freeForm must be one line"},
		{"cmd open single quote", w("CMD", "echo 'a"), "input cmd: the command line has a '"},
		{"cmd open double quote", w("CMD", `echo "a`), `input cmd: the command line has a "`},
		{"cmd ends with a backslash", w("CMD", `echo \`), `input cmd: the command line ends with a \`},
		{"cmd empty program", w("CMD", "'' x"), "input cmd: the program name is empty"},
		{"cmd an option", w("CMD", "-rf /"), "starts with -"},
		{"argv an option", w("CMD", "", "ARGV", "--help"), "input argv: the program \"--help\" starts with -"},
		{"freeForm an option", w("CMD", "", "FREEFORM", "-x"), "input freeForm"},
		{"program from a variable that is an option", w("CMD", "$MZ_T_DASH"), "starts with -"},
		{"no such program", w("CMD", "mz-no-such-program"), "not found on PATH"},
		{"no such program in argv", w("CMD", "", "ARGV", "mz-no-such-program\nx"), "input argv"},
		{"program a folder", w("CMD", "{dir}"), "not an executable file"},
		{"program missing path", w("CMD", "{dir}/nope"), "not found"},
		{"program not executable", w("CMD", "{dir}/plain"), "not an executable file"},
		{"expandArgumentVars yes", w("EXPANDARGUMENTVARS", "yes"), "input expandArgumentVars"},
		{"expandArgumentVars 1", w("EXPANDARGUMENTVARS", "1"), "input expandArgumentVars"},
		{"stripEmptyEnds yes", w("STRIPEMPTYENDS", "yes"), "input stripEmptyEnds"},
		{"stdinAddNewline maybe", w("STDINADDNEWLINE", "maybe"), "input stdinAddNewline"},
		{"stdinAddNewline bad with no stdin", w("STDINADDNEWLINE", "no", "STDIN", ""), "input stdinAddNewline"},
		{"chdir missing", w("CHDIR", "nope"), "input chdir: {wd}/nope is not a folder"},
		{"chdir a file", w("CHDIR", "{dir}/plain"), "is not a folder"},
		{"chdir dot dot", w("CHDIR", ".."), "without .. parts"},
		{"chdir a dot dot part", w("CHDIR", "{dir}/a/../a"), "without .. parts"},
		{"chdir two lines", w("CHDIR", "{dir}\n/"), "input chdir must be one line"},
		{"creates bad pattern", w("CREATES", "[a-"), "input creates is not a valid path pattern"},
		{"creates two lines", w("CREATES", "a\nb"), "input creates must be one line"},
		{"removes bad pattern", w("REMOVES", "x["), "input removes is not a valid path pattern"},
		{"removes two lines", w("REMOVES", "a\rb"), "input removes must be one line"},
	}
	cases = append(cases, negtest.Inject("CMD", base, "input cmd")...)
	cases = append(cases, negtest.Inject("FREEFORM", map[string]string{}, "input freeForm")...)
	cases = append(cases, negtest.Inject("ARGV", map[string]string{}, "input argv")...)
	cases = append(cases, negtest.Inject("CHDIR", base, "input chdir")...)
	t.Setenv("MZ_T_DASH", "-x")
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		if err := os.WriteFile(filepath.Join(dir, "plain"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		f := &fake{}
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, f.run)
			return r.Changed, f.calls, err
		}
	})
}
