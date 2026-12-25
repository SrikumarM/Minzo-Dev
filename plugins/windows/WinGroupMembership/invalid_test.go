// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: Get, Members, Resolve and Self are the reads allowed; MzGroup exists and Resolve
// knows alice, bob, carol and agent only.
func TestInvalidInputs(t *testing.T) {
	cases := []checktest.Case{
		{"name missing", map[string]string{"members": "alice"}, "name is required"},
		{"name empty", map[string]string{"name": "", "members": "alice"}, "name is required"},
		{"name spaces", map[string]string{"name": "   ", "members": "alice"}, "name is required"},
		{"name newline only", map[string]string{"name": "\n", "members": "alice"}, "name is required"},
		{"name only dots", map[string]string{"name": "...", "members": "alice"}, "the input name"},
		{"name 257 characters", map[string]string{"name": strings.Repeat("g", 257), "members": "alice"}, "the input name"},
		{"name with a new line", map[string]string{"name": "MzGroup\nAdministrators", "members": "alice"}, "the input name"},
		{"group missing", map[string]string{"name": "MzNoGroup", "members": "alice"}, "the input name"},
		{"members missing", map[string]string{"name": "MzGroup"}, "members is required"},
		{"members only commas", map[string]string{"name": "MzGroup", "members": " , ,\n"}, "members is required"},
		{"member with a tab", map[string]string{"name": "MzGroup", "members": "ali\tce"}, "the input members"},
		{"member unknown", map[string]string{"name": "MzGroup", "members": "alice, mallory"}, "the input members"},
		{"state unknown", map[string]string{"name": "MzGroup", "members": "carol", "state": "replace"}, "the input state"},
		{"state injection", map[string]string{"name": "MzGroup", "members": "carol", "state": "present;echo INJECTED"}, "the input state"},
	}
	for _, c := range `\/[]:;|=,+*?<>@"` {
		cases = append(cases, checktest.Case{Name: "name with " + string(c), Inputs: map[string]string{"name": "a" + string(c) + "b", "members": "alice"}, Want: "the input name"})
	}
	for _, p := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "member " + p, Inputs: map[string]string{"name": "MzGroup", "members": p}, Want: "the input members"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		err := run(r, func() (groups, error) { return f, nil })
		return f.calls, err
	})
}

// FuzzInputs: any inputs either fail before a change or succeed; a failed run makes no changing call.
func FuzzInputs(f *testing.F) {
	f.Add("MzGroup", "alice,carol", "present", false)
	f.Add("Administrators", "bob", "pure", true)
	f.Add("...", "x';Write-Output INJECTED;'", "replace", false)
	f.Add("a\\b", "$(Write-Output INJECTED)\n-x", "absent", true)
	f.Fuzz(func(t *testing.T, name, members, state string, checkOnly bool) {
		task.Out = io.Discard
		for _, v := range []string{name, members, state} {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, map[string]string{"name": name, "members": members, "state": state})
		fg := newFake()
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, func() (groups, error) { return fg, nil })
		if err != nil && len(fg.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fg.calls)
		}
		if checkOnly && len(fg.calls) > 0 {
			t.Fatalf("checkOnly made the changing calls %v", fg.calls)
		}
	})
}
