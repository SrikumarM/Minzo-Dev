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
// run, the sandbox is as it was. URLs and paths outside the sandbox are skipped.
func FuzzInputs(f *testing.F) {
	for _, s := range [][8]string{
		{"{dir}/a.tgz", "{dir}/out", "", "", "", "", "", "false"},
		{"{dir}/a.tgz", "{dir}/out", "app/bin", "", "u=rwX,go=rX", "", "true", "false"},
		{"{dir}/a.tgz", "{dir}/out", "", "*.log", "0640", "{dir}/f", "", "true"},
		{"a.tgz", "{dir}/out", "", "", "", "", "true", "false"},
		{"", "", "", "", "", "", "", "false"},
		{"{dir}/f", "{dir}/out", "", "", "", "", "", "false"},
		{"{dir}/a.tgz", "{dir}/f", "", "", "", "", "", "false"},
		{"{dir}/a.tgz", "/", "", "", "", "", "", "false"},
		{"{dir}/a.tgz", "{dir}/out", "*.txt", "*.log", "", "", "", "false"},
		{"{dir}/a.tgz", "{dir}/out", "[", "", "", "", "", "false"},
		{"{dir}/a.tgz", "{dir}/out", "", "", "u+q", "", "", "false"},
		{"{dir}/a.tgz", "{dir}/out", "", "", "", "done", "", "false"},
		{"{dir}/a.tgz", "{dir}/out", "", "", "", "", "yes", "false"},
		{"x;echo INJECTED", "$(echo INJECTED)", "`id`", "", "", "", "", "false"},
		{"{dir}/x|echo INJECTED", "{dir}/a&b", "", "", "'", "", "", "false"},
		{"{dir}/a.tgz", "{dir}/o\nut", "", "", "", "", "", "true"},
		{"-x", "--x", "", "", "", "", "", "false"},
		{"{dir}/../a.tgz", "{dir}/out/..", "../*", "/etc", "", "", "", "false"},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6], s[7] == "true")
	}
	f.Fuzz(func(t *testing.T, src, dest, include, exclude, mode, creates, remote string, checkOnly bool) {
		task.Out = io.Discard
		dir := t.TempDir()
		wd := filepath.Join(dir, "a", "b")
		if err := os.MkdirAll(wd, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Chdir(wd)
		sandbox(t, dir)
		if strings.Contains(src, "://") {
			return // no network in a fuzz run
		}
		in := map[string]string{"SRC": src, "DEST": dest, "INCLUDE": include, "EXCLUDE": exclude, "MODE": mode, "CREATES": creates, "REMOTESRC": remote}
		for k, v := range in {
			v = strings.ReplaceAll(v, "{dir}", dir)
			if strings.ContainsRune(v, 0) {
				return // the environment cannot carry a NUL byte
			}
			if k == "DEST" && strings.TrimSpace(v) != "" {
				if a, err := filepath.Abs(strings.TrimSpace(v)); err != nil || !strings.HasPrefix(a, dir+string(filepath.Separator)) {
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
