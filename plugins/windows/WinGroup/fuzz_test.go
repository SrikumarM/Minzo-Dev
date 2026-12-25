// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// FuzzInputs: no panic; a check-only run makes no changing call; a real run that worked changes nothing the
// second time. The fake holds the group Devs with alice and knows alice, bob and carol.
func FuzzInputs(f *testing.F) {
	for _, s := range [][5]string{
		{"Devs", "", "", "", ""},
		{"Builders", "present", "CI", "alice, .\\Bob", "add"},
		{"Devs", "", "dev team 2", "bob\ncarol", "replace"},
		{"Devs", "", "", "PC\\alice", "remove"},
		{"Devs", "absent", "", "", ""},
		{"a\\b", "gone", "", "mallory", "set"},
		{"x';Write-Output INJECTED;'", "", "$(Write-Output INJECTED)", "-x,%COMSPEC%", ""},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], false)
	}
	f.Fuzz(func(t *testing.T, name, state, description, members, action string, checkOnly bool) {
		task.Out = io.Discard
		in := map[string]string{"name": name, "state": state, "description": description, "members": members, "membersAction": action}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+task.EnvName(k), v)
		}
		fk := &fakeGroups{desc: map[string]string{"Devs": "dev team"}, members: map[string][]string{"Devs": {"S-alice"}}}
		open := func() (groups, error) { return fk, nil }
		err := run(&task.Run{CheckOnly: checkOnly}, open)
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("a check-only run made the calls %q", fk.calls)
		}
		if err == nil && !checkOnly {
			fk.calls = nil
			if r := (&task.Run{}); run(r, open) != nil || r.Changed || len(fk.calls) > 0 {
				t.Fatalf("second run: changed %v, calls %q", r.Changed, fk.calls)
			}
		}
	})
}
