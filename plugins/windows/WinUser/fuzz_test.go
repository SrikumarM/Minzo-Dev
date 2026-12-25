// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fuzzInputs are the inputs FuzzInputs sets, in the order of its string arguments; the password is the fifth.
var fuzzInputs = []string{"name", "state", "fullName", "description", "password", "updatePassword", "passwordNeverExpires",
	"userCannotChangePassword", "accountDisabled", "passwordExpired", "accountLocked", "homeDirectory", "loginScript",
	"profile", "groups", "groupsAction"}

// FuzzInputs: no panic; an error never shows the password; a check-only run makes no changing call and no test
// logon; a real run that worked changes nothing the second time. The fake holds the user builder.
func FuzzInputs(f *testing.F) {
	for _, s := range [][16]string{
		{"builder", "", "", "", "", "", "", "", "", "", "", "", "", "", "", ""},
		{"svc", "present", "Service", "runs jobs", "S3cret-Pass!", "", "true", "true", "false", "", "", `C:\home`, "logon.cmd", `C:\p`, "Administrators, Users", "add"},
		{"builder", "", "Build 2", "", "N3w-Passw0rd", "always", "false", "", "true", "true", "false", "", "", "", "Users", "replace"},
		{"builder", "", "", "", "", "on_create", "", "", "", "", "", "", "", "", "Remote Desktop Users", "remove"},
		{"builder", "absent", "", "", "", "", "", "", "", "", "", "", "", "", "", ""},
		{"new", "", "", "", "Pw-only-once1", "", "", "", "", "true", "", "", "", "", "", ""},
		{"a|b", "disabled", "", "", "x';Write-Output INJECTED;'", "never", "yes", "1", "maybe", "yes", "true", "a\nb", "a\tb", "a\nb", "Bad|Group,...", "set"},
		{"svc", "", "", "", "Pass\nWith newline 9", "", "", "", "", "", "", "", "", "", strings.Repeat("g", 257), ""},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6], s[7], s[8], s[9], s[10], s[11], s[12], s[13], s[14], s[15], false)
	}
	f.Fuzz(func(t *testing.T, name, state, fullName, description, password, update, never, cannot, disabled, expired, locked,
		home, script, profile, groups, action string, checkOnly bool) {
		task.Out = io.Discard
		in := []string{name, state, fullName, description, password, update, never, cannot, disabled, expired, locked,
			home, script, profile, groups, action}
		for i, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+task.EnvName(fuzzInputs[i]), v)
		}
		fk := newFake()
		open := func() (users, error) { return fk, nil }
		err := run(&task.Run{CheckOnly: checkOnly}, open)
		// A short password, or one that another input holds too, may show up in an error for that other input.
		others := slices.Delete(slices.Clone(in), 4, 5)
		if len(password) >= 8 && !slices.ContainsFunc(others, func(v string) bool { return strings.Contains(v, password) }) &&
			strings.Contains(fmt.Sprint(err), password) {
			t.Fatalf("the error shows the password: %v", err)
		}
		if checkOnly && (len(fk.calls) > 0 || fk.logons > 0) {
			t.Fatalf("a check-only run made the calls %q and %d test logons", fk.calls, fk.logons)
		}
		if err == nil && !checkOnly {
			fk.calls = nil
			if r := (&task.Run{}); run(r, open) != nil || r.Changed || len(fk.calls) > 0 {
				t.Fatalf("second run: changed %v, calls %q", r.Changed, fk.calls)
			}
		}
	})
}
