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

// FuzzInputs runs the task on any inputs in a sandbox: no panic, and after an error, or in a check-only
// run, the sandbox is as it was. Inputs that would reach outside the sandbox are skipped, as
// removeSources would delete real files.
func FuzzInputs(f *testing.F) {
	for _, s := range [][7]string{
		{"{dir}/src", "{dir}/out.tgz", "", "", "", "", "false"},
		{"{dir}/src\n{dir}/d", "{dir}/out.zip", "auto", "*.log\nin/*", "false", "0600", "false"},
		{"{dir}/src", "{dir}/out.bin", "tar", "", "true", "0644", "false"},
		{"{dir}/src", "{dir}/out.tar", "", "", "true", "", "true"},
		{"", "", "", "", "", "", "false"},
		{"src", "out.tgz", "", "", "", "", "false"},
		{"{dir}/src/../src", "{dir}/out.tgz", "", "", "", "", "false"},
		{"{dir}/src\n{dir}/other/src", "{dir}/out.tgz", "", "", "", "", "false"},
		{"{dir}/src", "{dir}/src/out.tgz", "", "", "", "", "false"},
		{"{dir}/src", "{dir}/out.tgz", "zip", "", "", "", "false"},
		{"{dir}/src", "{dir}/out.rar", "", "", "", "", "false"},
		{"{dir}/src", "{dir}/out.tgz", "", "[", "", "", "false"},
		{"{dir}/src", "{dir}/out.tgz", "", "*.log", "true", "", "false"},
		{"{dir}/src", "{dir}/out.tgz", "", "", "yes", "", "false"},
		{"{dir}/src", "{dir}/out.tgz", "", "", "", "-1", "false"},
		{"{dir}/src", "{dir}/out.tgz", "", "", "", "99999999999999999999", "false"},
		{"x;echo INJECTED", "$(echo INJECTED)", "`id`", "", "", "", "false"},
		{"{dir}/x|echo INJECTED", "{dir}/a&b.tgz", "", "", "", "'", "false"},
		{"{dir}/src", "{dir}/o\nut.tgz", "", "", "", "", "true"},
		{"-x", "--x", "", "", "", "", "false"},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6] == "true")
	}
	f.Fuzz(func(t *testing.T, paths, dest, format, exclude, remove, mode string, checkOnly bool) {
		task.Out = io.Discard
		dir := t.TempDir()
		wd := filepath.Join(dir, "a", "b")
		if err := os.MkdirAll(wd, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Chdir(wd)
		sandbox(t, dir)
		in := map[string]string{"PATHS": paths, "DEST": dest, "FORMAT": format, "EXCLUDE": exclude, "REMOVESOURCES": remove, "MODE": mode}
		for k, v := range in {
			v = strings.ReplaceAll(v, "{dir}", dir)
			if strings.ContainsRune(v, 0) {
				return // the environment cannot carry a NUL byte
			}
			if k == "PATHS" || k == "DEST" {
				for _, l := range strings.FieldsFunc(v, func(r rune) bool { return r == '\n' || r == '\r' }) {
					if a, err := filepath.Abs(strings.TrimSpace(l)); err != nil || !within(dir, a) {
						return
					}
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
