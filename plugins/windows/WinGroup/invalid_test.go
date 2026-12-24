// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: Get, Members and Resolve are the reads allowed; the group Devs exists and Resolve
// knows alice, bob and carol only.
func TestInvalidInputs(t *testing.T) {
	cases := []checktest.Case{
		{"name missing", map[string]string{}, "name is required"},
		{"name empty", map[string]string{"name": ""}, "name is required"},
		{"name spaces", map[string]string{"name": "   "}, "name is required"},
		{"name newline only", map[string]string{"name": "\n"}, "name is required"},
		{"name only dots", map[string]string{"name": "..."}, "the input name"},
		{"name dots and spaces", map[string]string{"name": " . "}, "the input name"},
		{"name 257 characters", map[string]string{"name": strings.Repeat("g", 257)}, "the input name"},
		{"name with a new line", map[string]string{"name": "Devs\nAdministrators"}, "the input name"},
		{"state unknown", map[string]string{"name": "Devs", "state": "gone"}, "the input state"},
		{"membersAction unknown", map[string]string{"name": "Devs", "membersAction": "set"}, "the input membersAction"},
		{"member unknown", map[string]string{"name": "New", "members": "alice, mallory"}, "mallory is not found"},
	}
	for _, c := range `\/[]:;|=,+*?<>@"` {
		cases = append(cases, checktest.Case{Name: "name with " + string(c), Inputs: map[string]string{"name": "a" + string(c) + "b"}, Want: "the input name"})
	}
	for _, p := range []string{"x';Write-Output INJECTED;'", `x"`, "x|Write-Output INJECTED", "/x"} {
		cases = append(cases, checktest.Case{Name: "name " + p, Inputs: map[string]string{"name": p}, Want: "the input name"})
	}
	for _, p := range []string{"$(Write-Output INJECTED)", "x`", "x&echo INJECTED", "%COMSPEC%", "-x"} {
		cases = append(cases, checktest.Case{Name: "member " + p, Inputs: map[string]string{"name": "Devs", "members": p}, Want: "is not found"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fakeGroups{desc: map[string]string{"Devs": "dev team"}, members: map[string][]string{"Devs": {"S-alice"}}}
		err := run(r, func() (groups, error) { return f, nil })
		return f.calls, err
	})
}
