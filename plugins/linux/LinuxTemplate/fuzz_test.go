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

// FuzzInputs runs the task on any inputs and template text in a sandbox: no panic, and after an error, or
// in a check-only run, the sandbox is as it was. Paths outside the sandbox are skipped.
func FuzzInputs(f *testing.F) {
	for _, s := range [][8]string{
		{"{dir}/t.j2", "{dir}/out", "x: 1", "{{ x }}\n", "", "", "", "false"},
		{"t2.j2", "out", "{\"x\": [1, 2]}", "{% for i in x %}{{ i }}{% endfor %}", "0600", `\r\n`, "", "true"},
		{"{dir}/t.j2", "{dir}/d", "", "a", "", "", "", "false"},
		{"{dir}/t.j2", "{dir}/out", "vars: 1", "a", "", "", "", "false"},
		{"{dir}/t.j2", "{dir}/out", "- a", "a", "", "", "", "false"},
		{"{dir}/t.j2", "{dir}/out", "", "{% if %}", "", "", "", "false"},
		{"{dir}/t.j2", "{dir}/out", "", "{{ nope }}", "", "", "", "false"},
		{"{dir}/t.j2", "{dir}/out", "", "a", "u+q", "LF", "{{", "false"},
		{"{dir}/t.j2", "{dir}/out", "", "a", "preserve", "", "<%", "true"},
		{"x;echo INJECTED", "$(echo INJECTED)", "`id`: 1", "a", "", "", "", "false"},
		{"{dir}/../t.j2", "{dir}/o\nut", "", "a", "", "", "", "true"},
		{"-x", "--x", "", "a", "", "", "", "false"},
		{"", "", "", "", "", "", "", "false"},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6], s[7] == "true")
	}
	f.Fuzz(func(t *testing.T, src, dest, variables, text, mode, newline, blockStart string, checkOnly bool) {
		task.Out = io.Discard
		dir := t.TempDir()
		wd := filepath.Join(dir, "a", "b")
		if err := os.MkdirAll(wd, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Chdir(wd)
		sandbox(t, dir)
		for _, p := range []string{filepath.Join(dir, "t.j2"), filepath.Join(wd, "t2.j2")} {
			if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		in := map[string]string{"SRC": src, "DEST": dest, "VARIABLES": variables, "MODE": mode,
			"NEWLINESEQUENCE": newline, "BLOCKSTARTSTRING": blockStart}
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
