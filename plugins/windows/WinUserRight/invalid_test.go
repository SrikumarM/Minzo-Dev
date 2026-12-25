// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: Holders, Resolve and Self are the reads allowed; Resolve knows alice, bob, carol,
// agent, admins, everyone and guests only, and a right holding Unknown is one Windows does not know.
func TestInvalidInputs(t *testing.T) {
	cases := []checktest.Case{
		{"name missing", map[string]string{"users": "alice"}, "name is required"},
		{"name empty", map[string]string{"name": "", "users": "alice"}, "name is required"},
		{"name spaces", map[string]string{"name": "   ", "users": "alice"}, "name is required"},
		{"name newline only", map[string]string{"name": "\n", "users": "alice"}, "name is required"},
		{"name not a constant", map[string]string{"name": "Log on as a service", "users": "alice"}, "the input name"},
		{"name without Se", map[string]string{"name": "BatchLogonRight", "users": "alice"}, "the input name"},
		{"name without the suffix", map[string]string{"name": "SeServiceLogon", "users": "alice"}, "the input name"},
		{"name with a new line", map[string]string{"name": "SeBackupPrivilege\nSeTcbPrivilege", "users": "alice"}, "the input name"},
		{"name too long", map[string]string{"name": "Se" + strings.Repeat("x", 61) + "Right", "users": "alice"}, "the input name"},
		{"name unknown to Windows", map[string]string{"name": "SeUnknownRight", "users": "alice"}, "the input name"},
		{"users missing", map[string]string{"name": "SeBackupPrivilege"}, "users is required"},
		{"users only commas", map[string]string{"name": "SeBackupPrivilege", "users": ",\n,"}, "users is required"},
		{"user with a tab", map[string]string{"name": "SeBackupPrivilege", "users": "ali\tce"}, "the input users"},
		{"user unknown", map[string]string{"name": "SeBackupPrivilege", "users": "alice,mallory"}, "the input users"},
		{"action unknown", map[string]string{"name": "SeBackupPrivilege", "users": "carol", "action": "grant"}, "the input action"},
		{"action injection", map[string]string{"name": "SeBackupPrivilege", "users": "carol", "action": "add;echo INJECTED"}, "the input action"},
		{"action dash", map[string]string{"name": "SeBackupPrivilege", "users": "carol", "action": "-add"}, "the input action"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases,
			checktest.Case{Name: "name " + p, Inputs: map[string]string{"name": "Se" + p + "Right", "users": "alice"}, Want: "the input name"},
			checktest.Case{Name: "user " + p, Inputs: map[string]string{"name": "SeBackupPrivilege", "users": p}, Want: "the input users"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		err := run(r, func() (policy, error) { return f, nil })
		return f.calls, err
	})
}

// FuzzInputs: any inputs either fail before a change or succeed; a failed run makes no changing call.
func FuzzInputs(f *testing.F) {
	f.Add("SeBackupPrivilege", "carol,admins", "set", false)
	f.Add("SeDenyNetworkLogonRight", "everyone", "add", true)
	f.Add("SeServiceLogonRight", "carol", "set", false)
	f.Add("Se$(Write-Output INJECTED)Right", "x';Write-Output INJECTED;'", "grant", false)
	f.Add("SeUnknownRight", "-x\n/x", "remove", true)
	f.Fuzz(func(t *testing.T, name, users, action string, checkOnly bool) {
		task.Out = io.Discard
		for _, v := range []string{name, users, action} {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, map[string]string{"name": name, "users": users, "action": action})
		fp := newFake()
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, func() (policy, error) { return fp, nil })
		if err != nil && len(fp.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fp.calls)
		}
		if checkOnly && len(fp.calls) > 0 {
			t.Fatalf("checkOnly made the changing calls %v", fp.calls)
		}
	})
}
