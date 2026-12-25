// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// FuzzInputs runs random inputs through the fake runner only: no panic, and no run after an error
// or in checkOnly.
func FuzzInputs(f *testing.F) {
	f.Add("echo hi", "", "", "", "", "", "", "", false)
	f.Add("", "", "printf\n%s\n$HOME", "", "made", "", "in", "false", true)
	f.Add("x;echo INJECTED", "", "", "..", "[a-", "", "", "yes", false)
	f.Add("$(echo INJECTED)", "true", "", "-x", "", "x\ny", "", "", false)
	f.Add("'open", "", "`echo INJECTED`", "/", "", "*", "", "maybe", true)
	f.Add("-rf /", "", "", "a\x00b", "", "", "\n", "", false)
	f.Fuzz(func(t *testing.T, cmd, free, argv, chdir, creates, removes, stdin, expandVars string, checkOnly bool) {
		in := map[string]string{"CMD": cmd, "FREEFORM": free, "ARGV": argv, "CHDIR": chdir,
			"CREATES": creates, "REMOVES": removes, "STDIN": stdin, "EXPANDARGUMENTVARS": expandVars}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				return // the environment cannot hold a NUL byte, so the agent can never pass one
			}
		}
		t.Chdir(t.TempDir())
		for k, v := range in {
			t.Setenv("INPUT_"+k, v)
		}
		task.Out = io.Discard
		fk := &fake{}
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, fk.run)
		switch {
		case err != nil && len(fk.calls) > 0:
			t.Fatalf("error %v after the run %q", err, fk.calls)
		case checkOnly && len(fk.calls) > 0:
			t.Fatalf("checkOnly ran %q", fk.calls)
		case len(fk.calls) > 1:
			t.Fatalf("more than one run: %q", fk.calls)
		}
	})
}
