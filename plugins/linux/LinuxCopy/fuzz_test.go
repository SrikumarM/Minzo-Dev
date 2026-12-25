// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/fileattrs"
	"minzo.dev/plugins/linux/internal/negtest"
)

// FuzzInputs runs the task on any inputs in a sandbox: no panic, and after an error, or in a check-only
// run, the sandbox is as it was. Paths outside the sandbox, a validate command, and the immutable and
// append-only attributes (which would keep the test from cleaning up) are skipped.
func FuzzInputs(f *testing.F) {
	for _, s := range [][8]string{
		{"{dir}/src/f", "{dir}/out", "", "", "", "", "", "false"},
		{"{dir}/src/", "{dir}/d", "", "u+x,g-w", "0750", "", "true", "false"},
		{"{dir}/src", "{dir}/new/", "", "preserve", "", "+d", "", "true"},
		{"", "{dir}/c", "secret\n", "0600", "", "", "false", "false"},
		{"", "", "", "", "", "", "", "false"},
		{"src/f", "out", "", "", "", "", "", "false"},
		{"{dir}/src/../src", "{dir}/out", "", "", "", "", "", "false"},
		{"{dir}/src", "{dir}/src/in", "", "", "", "", "", "false"},
		{"{dir}/src/f", "{dir}/out", "x", "", "", "", "", "false"},
		{"{dir}/src/f", "{dir}/out", "", "999", "", "", "", "false"},
		{"{dir}/src/f", "{dir}/out", "", "u+q", "", "", "", "false"},
		{"{dir}/src/f", "{dir}/out", "", "", "preserve", "", "", "false"},
		{"{dir}/src/f", "{dir}/out", "", "", "", "+q", "", "false"},
		{"{dir}/src/f", "{dir}/out", "", "", "", "", "yes", "false"},
		{"x;echo INJECTED", "$(echo INJECTED)", "`id`", "", "", "", "", "false"},
		{"{dir}/x|echo INJECTED", "{dir}/a&b", "", "'", "", "", "", "false"},
		{"{dir}/src/f", "{dir}/o\nut", "", "", "", "", "", "true"},
		{"-x", "--x", "", "", "", "", "", "false"},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6], s[7] == "true")
	}
	f.Fuzz(func(t *testing.T, src, dest, content, mode, dirMode, attributes, force string, checkOnly bool) {
		if strings.ContainsAny(attributes, "ia") {
			return
		}
		task.Out = io.Discard
		dir := t.TempDir()
		wd := filepath.Join(dir, "a", "b")
		if err := os.MkdirAll(wd, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Chdir(wd)
		sandbox(t, dir)
		in := map[string]string{"SRC": src, "DEST": dest, "CONTENT": content, "MODE": mode, "DIRECTORYMODE": dirMode, "ATTRIBUTES": attributes, "FORCE": force}
		for k, v := range in {
			v = strings.ReplaceAll(v, "{dir}", dir)
			if strings.ContainsRune(v, 0) {
				return // the environment cannot carry a NUL byte
			}
			if (k == "SRC" || k == "DEST") && strings.TrimSpace(v) != "" {
				if a, err := filepath.Abs(strings.TrimSpace(v)); err != nil || !fileattrs.Within(dir, a) || fileattrs.Within(a, dir) {
					return
				}
			}
			t.Setenv("INPUT_"+k, v)
		}
		before := negtest.Snapshot(t, dir)
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r)
		if err != nil && r.Changed {
			t.Errorf("changed after the error %v", err)
		}
		if (err != nil || checkOnly) && negtest.Snapshot(t, dir) != before {
			t.Errorf("the sandbox changed (error %v, checkOnly %v)", err, checkOnly)
		}
	})
}
