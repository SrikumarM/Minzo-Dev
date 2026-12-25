// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// FuzzInputs runs the task on any inputs against a file in a sandbox: no panic, and after an error, or in a
// check-only run, the sandbox is as it was. The path stays in the sandbox and validate stays empty, so the
// fuzzer never runs a program.
func FuzzInputs(f *testing.F) {
	for _, s := range [][7]string{
		{"^#?Port .*$", "Port 2222", "", "", "", "", "false"},
		{`^(\w+)=1$`, "${1}=on", `\[s\]`, "", "latin-1", "0600", "false"},
		{"=1$", "=2", "", `\[t\]`, "ascii", "", "true"},
		{"x", "y", "A|B", "C", "utf-8", "u+x", "false"},
		{"", "", "", "", "", "", "false"},
		{"(", "", "", "", "", "", "false"},
		{"a", "\u20ac", "", "", "latin-1", "", "false"},
		{"a", "b", "(", "[", "cp1252", "999", "false"},
		{"x;echo INJECTED", "$(echo INJECTED)", "`id`", "|", "-x", "-1", "true"},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6] == "true")
	}
	f.Fuzz(func(t *testing.T, re, replace, after, before, encoding, mode string, checkOnly bool) {
		task.Out = io.Discard
		dir := t.TempDir()
		p := filepath.Join(dir, "f")
		if err := os.WriteFile(p, []byte("a\n[s]\nk=1\n#Port 22\r\n[t]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		in := map[string]string{"PATH": p, "REGEXP": re, "REPLACE": replace, "AFTER": after, "BEFORE": before,
			"ENCODING": encoding, "MODE": mode}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // the environment cannot carry a NUL byte
			}
			t.Setenv("INPUT_"+k, v)
		}
		before0 := negtest.Snapshot(t, dir)
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r)
		if err != nil && r.Changed {
			t.Errorf("changed after the error %v", err)
		}
		if (err != nil || checkOnly) && negtest.Snapshot(t, dir) != before0 {
			t.Errorf("the sandbox changed (error %v, checkOnly %v)", err, checkOnly)
		}
	})
}
