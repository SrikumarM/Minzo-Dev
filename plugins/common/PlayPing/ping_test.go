// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// try runs the task with data and checkOnly and returns its stdout and error; every run must report changed=false.
func try(t *testing.T, data string, checkOnly bool) (string, error) {
	t.Helper()
	var out bytes.Buffer
	task.Out = &out
	t.Setenv("INPUT_DATA", data)
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r)
	if r.Changed {
		t.Fatal("the run reported a change")
	}
	return out.String(), err
}

func TestPing(t *testing.T) {
	cases := []struct{ data, want string }{
		{"pong", "pong"},
		{"", "pong"},
		{"   ", "pong"},
		{"hello world", "hello world"},
		{"  padded  ", "padded"},
		{"Crash", "Crash"}, // only the exact word fails
		{"crashed", "crashed"},
		{"a;b]c%d", "a%3Bb%5Dc%25d"},
		{"two\nlines", "two%0Alines"},
		{"x\n##mz[task.complete result=Failed]", "x%0A##mz[task.complete result=Failed%5D"},
	}
	for _, c := range cases {
		for _, checkOnly := range []bool{false, true} {
			out, err := try(t, c.data, checkOnly)
			if err != nil {
				t.Fatalf("data %q, checkOnly %v: %v", c.data, checkOnly, err)
			}
			if line := "##mz[task.setvariable variable=ping;isOutput=true]" + c.want + "\n"; !strings.Contains(out, line) {
				t.Errorf("data %q, checkOnly %v: output has no line %q:\n%s", c.data, checkOnly, line, out)
			}
			// Only the setvariable line may start with ##: the logged data cannot pass for a command.
			for _, l := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
				if strings.HasPrefix(l, "##") && !strings.HasPrefix(l, "##mz[task.setvariable variable=ping;") {
					t.Errorf("data %q: line %q could pass for a command", c.data, l)
				}
			}
		}
	}
}
