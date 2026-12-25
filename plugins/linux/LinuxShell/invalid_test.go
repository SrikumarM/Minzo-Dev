// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before the shell runs; the fake records every run. The commands
// themselves are shell text by design, so shell syntax in cmd is never an error here.
func TestInvalid(t *testing.T) {
	base := map[string]string{"CMD": "true"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"no commands", w("CMD", ""), "input cmd is required"},
		{"cmd spaces", w("CMD", "   "), "input cmd is required"},
		{"cmd only newlines", w("CMD", "\n\n"), "input cmd is required"},
		{"cmd and freeForm", w("FREEFORM", "true"), "not both"},
		{"executable relative", w("EXECUTABLE", "bin/sh"), "input executable \"bin/sh\" must be an absolute path"},
		{"executable dot slash", w("EXECUTABLE", "./sh"), "must be an absolute path"},
		{"executable dot dot", w("EXECUTABLE", "/bin/../bin/sh"), "input executable must be a path without .. parts"},
		{"executable with an option", w("EXECUTABLE", "/bin/sh -e"), "may hold only"},
		{"executable an option", w("EXECUTABLE", "-sh"), "starts with -"},
		{"executable not found", w("EXECUTABLE", "mz-no-such-shell"), "input executable: the shell mz-no-such-shell is not found on PATH"},
		{"executable a folder", w("EXECUTABLE", "{dir}"), "not an executable file"},
		{"executable not executable", w("EXECUTABLE", "{dir}/plain"), "not an executable file"},
		{"executable two lines", w("EXECUTABLE", "/bin/sh\n/bin/bash"), "input executable must be one line"},
		{"stdinAddNewline yes", w("STDINADDNEWLINE", "yes"), "input stdinAddNewline"},
		{"chdir missing", w("CHDIR", "nope"), "input chdir: {wd}/nope is not a folder"},
		{"chdir a file", w("CHDIR", "{dir}/plain"), "is not a folder"},
		{"chdir dot dot", w("CHDIR", "../.."), "without .. parts"},
		{"chdir two lines", w("CHDIR", "/\n/tmp"), "input chdir must be one line"},
		{"creates bad pattern", w("CREATES", "[a-"), "input creates is not a valid path pattern"},
		{"creates two lines", w("CREATES", "a\nb"), "input creates must be one line"},
		{"removes bad pattern", w("REMOVES", "["), "input removes is not a valid path pattern"},
		{"removes two lines", w("REMOVES", "a\nb"), "input removes must be one line"},
	}
	cases = append(cases, negtest.Inject("EXECUTABLE", base, "input executable")...)
	cases = append(cases, negtest.Inject("CHDIR", base, "input chdir")...)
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
