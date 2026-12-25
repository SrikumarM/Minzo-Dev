// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// try runs the task with msg and returns its stdout and error; no run may report a change or set a variable.
func try(t testing.TB, msg string, checkOnly bool) (string, error) {
	t.Helper()
	var out bytes.Buffer
	task.Out = &out
	if os.Setenv("INPUT_MSG", msg) != nil {
		t.Skip("the environment cannot hold the value")
	}
	defer os.Unsetenv("INPUT_MSG")
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r)
	if r.Changed || out.Len() != 0 {
		t.Fatalf("msg %q: changed %v, output %q", msg, r.Changed, out.String())
	}
	return out.String(), err
}

func TestFail(t *testing.T) {
	cases := []struct{ msg, want string }{
		{"", "The step failed as asked"},
		{"   ", "The step failed as asked"},
		{"\n", "The step failed as asked"},
		{"the release window is closed", "the release window is closed"},
		{"  padded  ", "padded"},
		{"x;echo INJECTED", "x;echo INJECTED"},
		{"$(echo INJECTED) `id` | & \" '", "$(echo INJECTED) `id` | & \" '"},
		{"-x", "-x"},
		{"two\nlines", "two\nlines"},
	}
	for _, c := range cases {
		for _, checkOnly := range []bool{false, true} {
			_, err := try(t, c.msg, checkOnly)
			if err == nil || err.Error() != c.want {
				t.Errorf("msg %q, checkOnly %v: err = %v, want %q", c.msg, checkOnly, err, c.want)
			}
		}
	}
}

// The error reaches the agent as one escaped logging command: a message cannot pass for another command.
func TestFailEscaped(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	task.Error("x\n##mz[task.complete result=Succeeded]")
	if want := "##mz[task.logissue type=error]x%0A##mz[task.complete result=Succeeded%5D\n"; out.String() != want {
		t.Errorf("got %q, want %q", out.String(), want)
	}
}
