// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: Find is the read allowed; the fake holds the rule Web for every name.
func TestInvalidInputs(t *testing.T) {
	tcp := func(k, v string) map[string]string { return map[string]string{"name": "Web", "protocol": "tcp", k: v} }
	cases := []checktest.Case{
		{"name missing", map[string]string{}, "name is required"},
		{"name spaces", map[string]string{"name": "   "}, "name is required"},
		{"name newline only", map[string]string{"name": "\n"}, "name is required"},
		{"name with a new line", map[string]string{"name": "Web\nOther"}, "the input name"},
		{"state unknown", map[string]string{"name": "Web", "state": "removed"}, "the input state"},
		{"enabled yes", map[string]string{"name": "Web", "enabled": "yes"}, "the input enabled"},
		{"enabled 1", map[string]string{"name": "Web", "enabled": "1"}, "the input enabled"},
		{"direction both", map[string]string{"name": "Web", "direction": "both"}, "the input direction"},
		{"action deny", map[string]string{"name": "Web", "action": "deny"}, "the input action"},
		{"protocol icmp", map[string]string{"name": "Web", "protocol": "icmp"}, "the input protocol"},
		{"port 0", tcp("localPort", "0"), "the input localPort"},
		{"port 65536", tcp("localPort", "65536"), "the input localPort"},
		{"port negative", tcp("localPort", "-1"), "the input localPort"},
		{"port open range", tcp("localPort", "80-"), "the input localPort"},
		{"port reversed range", tcp("localPort", "100-50"), "the input localPort"},
		{"port word", tcp("localPort", "http"), "the input localPort"},
		{"port fraction", tcp("localPort", "1.5"), "the input localPort"},
		{"port any among others", tcp("localPort", "80,any"), "the input localPort"},
		{"port payload", tcp("localPort", "80;Write-Output INJECTED"), "the input localPort"},
		{"remote port too big", tcp("remotePort", "99999"), "the input remotePort"},
		{"ports with protocol any", map[string]string{"name": "Web", "protocol": "any", "localPort": "80"}, "the input localPort"},
		{"ports without protocol", map[string]string{"name": "Web", "localPort": "80"}, "the input localPort"},
		{"profile unknown", map[string]string{"name": "Web", "profiles": "home"}, "the input profiles"},
		{"program with a new line", map[string]string{"name": "Web", "program": "C:\\a.exe\nC:\\b.exe"}, "the input program"},
		{"absent with enabled maybe", map[string]string{"name": "Web", "state": "absent", "enabled": "maybe"}, "the input enabled"},
		{"absent with a bad port", map[string]string{"name": "Web", "state": "absent", "protocol": "tcp", "localPort": "0"}, "the input localPort"},
		{"absent with a bad profile", map[string]string{"name": "Web", "state": "absent", "profiles": "work"}, "the input profiles"},
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{rules: []rule{web}}
		err := run(r, f)
		return f.calls, err
	})
}

// TestPayloadsStayData: a rule name reaches PowerShell only in an environment variable, so a payload is a
// valid display name and is passed as written.
func TestPayloadsStayData(t *testing.T) {
	task.Out = &strings.Builder{}
	for _, p := range []string{"x';Write-Output INJECTED;'", "$(Write-Output INJECTED)", "x|Write-Output INJECTED", "-x"} {
		t.Setenv("INPUT_NAME", p)
		f := &fake{}
		if err := run(&task.Run{}, f); err != nil || len(f.calls) != 1 || !strings.Contains(f.calls[0], "DisplayName="+p+" ") {
			t.Errorf("name %q: calls %q err %v", p, f.calls, err)
		}
	}
}
