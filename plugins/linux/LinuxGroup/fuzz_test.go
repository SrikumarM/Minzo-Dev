// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// FuzzInputs: no panic, and a check-only run runs no command and changes no file. The fake group file holds
// root (0) and web (1001).
func FuzzInputs(f *testing.F) {
	for _, s := range [][9]string{
		{"app", "", "1500", "", "", "", "", "", ""},
		{"web", "present", "1002", "", "", "true", "", "", ""},
		{"web", "absent", "", "", "", "", "true", "", ""},
		{"svc", "", "", "true", "", "", "", "100", "999"},
		{"app", "", "", "", "true", "", "", "", ""},
		{"a:b", "gone", "-1", "yes", "1", "maybe", "x", "10", "5"},
		{"x;echo INJECTED", "", "1;echo INJECTED", "", "", "", "", strings.Repeat("9", 25), ""},
		{"-x", "absent", "", "", "", "", "", "", ""},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6], s[7], s[8], false)
	}
	f.Fuzz(func(t *testing.T, name, state, gid, system, local, nonUnique, force, gidMin, gidMax string, checkOnly bool) {
		task.Out = io.Discard
		in := map[string]string{"NAME": name, "STATE": state, "GID": gid, "SYSTEM": system, "LOCAL": local, "NONUNIQUE": nonUnique,
			"FORCE": force, "GIDMIN": gidMin, "GIDMAX": gidMax}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+k, v)
		}
		root, fk := fakeRoot(t), &fake{}
		before := negtest.Snapshot(t, root)
		run(&task.Run{CheckOnly: checkOnly}, root, fk.run)
		if checkOnly && (len(fk.calls) > 0 || negtest.Snapshot(t, root) != before) {
			t.Fatalf("a check-only run ran %q or changed a file", fk.calls)
		}
	})
}
