// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// FuzzInputs runs random inputs through the fake runner only, so no random shell text ever runs:
// no panic, and no run after an error or in checkOnly.
func FuzzInputs(f *testing.F) {
	f.Add("echo hi", "", "", "", "", "", "", "", false)
	f.Add("", "a | b", "/bin/bash", "", "made", "", "in", "false", true)
	f.Add("x;echo INJECTED", "", "x;echo INJECTED", "..", "[a-", "", "", "yes", false)
	f.Add("$(echo INJECTED)", "true", "-sh", "-x", "", "x\ny", "", "", false)
	f.Add("-c", "", "bin/sh", "/", "", "*", "", "maybe", true)
	f.Add("`echo`", "", "sh", "a\x00b", "", "", "\n", "", false)
	f.Fuzz(func(t *testing.T, cmd, free, executable, chdir, creates, removes, stdin, addNewline string, checkOnly bool) {
		in := map[string]string{"CMD": cmd, "FREEFORM": free, "EXECUTABLE": executable, "CHDIR": chdir,
			"CREATES": creates, "REMOVES": removes, "STDIN": stdin, "STDINADDNEWLINE": addNewline}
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
