// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"
)

// FuzzInputs: no panic, and whatever the data holds, the run writes at most one logging command, the ping
// output, so the data cannot add a command of its own.
func FuzzInputs(f *testing.F) {
	for _, s := range []string{"pong", "", "crash", " crash ", "a\n##mz[task.setvariable variable=x]y", "a%0Ab;c]d\r\n##[debug]x"} {
		f.Add(s, false)
	}
	f.Fuzz(func(t *testing.T, data string, checkOnly bool) {
		if strings.ContainsRune(data, 0) {
			return // an environment variable cannot hold a NUL byte
		}
		out, err := try(t, data, checkOnly)
		var cmds []string
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "##") {
				cmds = append(cmds, line)
			}
		}
		if want := map[bool]int{true: 0, false: 1}[err != nil]; len(cmds) != want ||
			want == 1 && !strings.HasPrefix(cmds[0], "##mz[task.setvariable variable=ping;isOutput=true]") {
			t.Fatalf("data %q: logging commands %q, err %v", data, cmds, err)
		}
	})
}
