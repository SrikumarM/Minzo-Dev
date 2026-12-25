// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// FuzzInputs runs random inputs through the fake runner only: no panic, and no run after an
// error or in checkOnly. The working folder holds one script, s.sh, with the #! line given.
func FuzzInputs(f *testing.F) {
	f.Add("s.sh a b", "", "", "", "", "", "#!/bin/sh\n", false)
	f.Add("", "s.sh 'x y'", "/bin/bash", ".", "made", "", "#! /usr/bin/env python3 -u\r\n", true)
	f.Add("x;echo INJECTED", "", "x;echo INJECTED", "..", "[a-", "", "#!sh", false)
	f.Add("$(echo INJECTED)", "s.sh", "-sh", "-x", "", "x\ny", "#!", false)
	f.Add("s.sh `x`", "", "bin/sh", "/", "", "*", "echo", true)
	f.Add("../s.sh", "", "sh", "a\x00b", "", "", "#!/bin/s\x00h", false)
	f.Fuzz(func(t *testing.T, cmd, free, executable, chdir, creates, removes, shebang string, checkOnly bool) {
		in := map[string]string{"CMD": cmd, "FREEFORM": free, "EXECUTABLE": executable, "CHDIR": chdir,
			"CREATES": creates, "REMOVES": removes}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				return // the environment cannot hold a NUL byte, so the agent can never pass one
			}
		}
		t.Chdir(t.TempDir())
		if err := os.WriteFile("s.sh", []byte(shebang+"\necho x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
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
