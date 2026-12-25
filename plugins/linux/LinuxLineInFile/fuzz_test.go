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
	for _, s := range [][9]string{
		{"x", "", "", "", "", "", "", "", "false"},
		{"Port 2222", "^#?Port ", "", "", "", "present", "0600", "", "false"},
		{"k=${1}", `^k=(\d+)`, "", "", "", "", "", "true", "true"},
		{"x", "", "x.y", "", "BOF", "", "u+x,g-w", "", "false"},
		{"x", "", "", `^\[s\]`, "", "", "", "first", "false"},
		{"", "^a", "", "", "", "absent", "", "", "false"},
		{"", "", "", "", "", "", "", "", "false"},
		{"x", "(", "", "", "", "", "", "", "false"},
		{"x", "a", "a", "", "", "", "", "", "false"},
		{"x", "", "", "(", "[", "", "", "", "false"},
		{"x\necho INJECTED", "", "", "", "", "gone", "999", "yes", "false"},
		{"x;echo INJECTED", "$(echo INJECTED)", "`id`", "|", "&", "", "-1", "", "true"},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6], s[7], s[8] == "true")
	}
	f.Fuzz(func(t *testing.T, line, re, search, after, before, state, mode, flag string, checkOnly bool) {
		task.Out = io.Discard
		dir := t.TempDir()
		p := filepath.Join(dir, "f")
		if err := os.WriteFile(p, []byte("a\n[s]\nk=1\n#Port 22\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		in := map[string]string{"PATH": p, "LINE": line, "REGEXP": re, "SEARCHSTRING": search, "INSERTAFTER": after,
			"INSERTBEFORE": before, "STATE": state, "MODE": mode, "BACKREFS": flag, "FIRSTMATCH": flag, "CREATE": flag}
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
