// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// Any inputs: no panic, and the command is started only when every input was valid.
func FuzzInputs(f *testing.F) {
	f.Add("/bin/sh -c true", "Q: x", "30", "false", "")
	f.Add("sh -c 'printf \"a b\"'", "(?i)password: s3cret\nQ: a\nQ: b", "0", "true", "/")
	for _, bad := range []string{"x;echo INJECTED", "$(echo INJECTED)", "`echo INJECTED`", "x|y", "x&&y", "x'y", `x"y`, "x\ny", "-x", `a\`} {
		f.Add(bad, bad, bad, bad, bad)
	}
	f.Add("/bin/sh", ".*: x", "-1", "yes", "/nope")
	f.Add("/bin/sh", "(: x", "604801", "", "")
	f.Fuzz(func(t *testing.T, command, responses, timeout, echo, chdir string) {
		in := map[string]string{"COMMAND": command, "RESPONSES": responses, "TIMEOUT": timeout, "ECHO": echo, "CHDIR": chdir}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
			t.Setenv("INPUT_"+k, v)
		}
		task.Out = io.Discard
		defer func() { task.Out = os.Stdout }()
		var calls []string
		start = fakeStart(&calls)
		defer func() { start = startPty }()
		_, readErr := read()
		for _, checkOnly := range []bool{true, false} {
			calls = nil
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r)
			if readErr != nil && (err == nil || len(calls) > 0 || r.Changed) {
				t.Fatalf("bad inputs %q: err %v, calls %q, changed %v", in, err, calls, r.Changed)
			}
			if checkOnly && len(calls) > 0 {
				t.Fatalf("check-only started %q", calls)
			}
		}
	})
}
