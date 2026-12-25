// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: Get, Groups and PasswordMatches are the reads allowed; the user builder exists.
func TestInvalidInputs(t *testing.T) {
	cases := []checktest.Case{
		{"name missing", map[string]string{}, "name is required"},
		{"name empty", map[string]string{"name": ""}, "name is required"},
		{"name spaces", map[string]string{"name": "   "}, "name is required"},
		{"name newline only", map[string]string{"name": "\n"}, "name is required"},
		{"name only dots", map[string]string{"name": "...", "password": "P@ss-1234"}, "the input name"},
		{"name dots and spaces", map[string]string{"name": ". .", "password": "P@ss-1234"}, "the input name"},
		{"name 21 characters", map[string]string{"name": strings.Repeat("u", 21), "password": "P@ss-1234"}, "the input name"},
		{"name with a new line", map[string]string{"name": "svc\nadmin", "password": "P@ss-1234"}, "the input name"},
		{"name with a tab", map[string]string{"name": "svc\tadmin", "password": "P@ss-1234"}, "the input name"},
		{"state unknown", map[string]string{"name": "builder", "state": "disabled"}, "the input state"},
		{"updatePassword unknown", map[string]string{"name": "builder", "updatePassword": "never"}, "the input updatePassword"},
		{"groupsAction unknown", map[string]string{"name": "builder", "groupsAction": "set"}, "the input groupsAction"},
		{"passwordNeverExpires yes", map[string]string{"name": "builder", "passwordNeverExpires": "yes"}, "passwordNeverExpires"},
		{"userCannotChangePassword 1", map[string]string{"name": "builder", "userCannotChangePassword": "1"}, "userCannotChangePassword"},
		{"accountDisabled maybe", map[string]string{"name": "builder", "accountDisabled": "maybe"}, "accountDisabled"},
		{"group with a bar", map[string]string{"name": "builder", "groups": "Administrators, Bad|Group"}, "the input groups"},
		{"group only dots", map[string]string{"name": "builder", "groups": "..."}, "the input groups"},
		{"group too long", map[string]string{"name": "builder", "groups": strings.Repeat("g", 257)}, "the input groups"},
		{"group payload", map[string]string{"name": "builder", "groups": "x';Write-Output INJECTED;'"}, "the input groups"},
		{"create without a password", map[string]string{"name": "svc"}, "needs a password"},
		{"passwordExpired yes", map[string]string{"name": "builder", "passwordExpired": "yes"}, "the input passwordExpired"},
		{"accountLocked true", map[string]string{"name": "builder", "accountLocked": "true"}, "the input accountLocked"},
		{"accountLocked 0", map[string]string{"name": "builder", "accountLocked": "0"}, "the input accountLocked"},
		{"expired on a never-expiring account", map[string]string{"name": "builder", "passwordExpired": "true"}, "passwordNeverExpires"},
		{"expired and never expires", map[string]string{"name": "builder", "passwordExpired": "true", "passwordNeverExpires": "true"}, "passwordNeverExpires"},
		{"homeDirectory with a new line", map[string]string{"name": "builder", "homeDirectory": "C:\\h\nD:\\x"}, "the input homeDirectory"},
		{"loginScript with a tab", map[string]string{"name": "builder", "loginScript": "a\tb.cmd"}, "the input loginScript"},
		{"profile with a new line", map[string]string{"name": "builder", "profile": "C:\\p\nx"}, "the input profile"},
	}
	for _, c := range `\/[]:;|=,+*?<>@"` {
		cases = append(cases, checktest.Case{Name: "name with " + string(c), Inputs: map[string]string{"name": "a" + string(c) + "b", "password": "P@ss-1234"}, Want: "the input name"})
	}
	for _, p := range []string{"x';Write-Output INJECTED;'", "$(Write-Output INJECTED)", `x"`, "x|Write-Output INJECTED", "/x"} {
		cases = append(cases, checktest.Case{Name: "name " + p, Inputs: map[string]string{"name": p, "password": "P@ss-1234"}, Want: "the input name"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		err := run(r, func() (users, error) { return f, nil })
		return f.calls, err
	})
}
