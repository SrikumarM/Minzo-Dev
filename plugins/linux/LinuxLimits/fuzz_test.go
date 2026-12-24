// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// FuzzInputs: any inputs either succeed or fail, never panic, and a failed run leaves the files as they were.
func FuzzInputs(f *testing.F) {
	seeds := [][6]string{
		{"app", "both", "nofile", "4096", "", ""},
		{"@1000:2000", "soft", "nice", "-20", "present", "/etc/security/limits.conf"},
		{"*", "hard", "core", "unlimited", "absent", "/etc/security/limits.d/x.conf"},
		{"", "both", "nofile", "1", "", ""},
		{"2000:1000", "hard", "nproc", "1", "", ""},
		{"x;echo INJECTED", "$(echo INJECTED)", "`id`", "-1", "gone", "../../etc/passwd"},
		{"-x", "both", "nofile", "1|echo", "", "/etc/security/limits.d/../../passwd"},
		{"app", "both", "nice", "20", "present", "/etc/security/limits.d/sub/x.conf"},
		{"a\nb", "soft", "nofile", "1\n2", "", "/"},
	}
	for _, s := range seeds {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], false)
	}
	f.Fuzz(func(t *testing.T, domain, typ, item, value, state, file string, checkOnly bool) {
		task.Out = io.Discard
		in := map[string]string{"DOMAIN": domain, "LIMITTYPE": typ, "ITEM": item, "VALUE": value, "STATE": state, "FILE": file}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
			t.Setenv("INPUT_"+k, v)
		}
		dir := t.TempDir()
		prepare(t, dir)
		before := negtest.Snapshot(t, dir)
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, dir, true)
		if err != nil || checkOnly {
			if after := negtest.Snapshot(t, dir); after != before {
				t.Fatalf("err %v, checkOnly %v, but the files changed", err, checkOnly)
			}
		}
		if err == nil && !checkOnly {
			r = &task.Run{}
			if err := run(r, dir, true); err != nil || r.Changed {
				t.Fatalf("second run changed %v, %v", r.Changed, err)
			}
		}
	})
}
