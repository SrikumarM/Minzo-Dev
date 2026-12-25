// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: a bad input fails before the firewall is read, so the fake records no call.
func TestInvalidInputs(t *testing.T) {
	with := func(k, v string) map[string]string {
		in := map[string]string{"profiles": "Domain", "state": "enabled"}
		in[k] = v
		return in
	}
	cases := []checktest.Case{
		{"nothing to manage", map[string]string{"profiles": "Domain"}, "nothing to manage"},
		{"nothing at all", map[string]string{}, "nothing to manage"},
		{"state spaces", with("state", "  "), "nothing to manage"},
		{"state newline only", with("state", "\n"), "nothing to manage"},
		{"state unknown", with("state", "on"), "the input state"},
		{"state bool", with("state", "true"), "the input state"},
		{"state yes", with("state", "yes"), "the input state"},
		{"state number", with("state", "1"), "the input state"},
		{"inbound unknown", with("inboundAction", "deny"), "the input inboundAction"},
		{"inbound not_configured", with("inboundAction", "not_configured"), "the input inboundAction"},
		{"outbound unknown", with("outboundAction", "drop"), "the input outboundAction"},
		{"outbound negative", with("outboundAction", "-1"), "the input outboundAction"},
		{"profile unknown", with("profiles", "Work"), "the input profiles"},
		{"profile all", with("profiles", "All"), "the input profiles"},
		{"profile any", with("profiles", "Any"), "the input profiles"},
		{"profile one bad of two", with("profiles", "Domain,Home"), "the input profiles"},
		{"profile dash", with("profiles", "-Public"), "the input profiles"},
		{"profile inner space", with("profiles", "Pub lic"), "the input profiles"},
		{"profile tab", with("profiles", "Public\tPrivate"), "the input profiles"},
		{"profile huge", with("profiles", strings.Repeat("a", 40000)), "the input profiles"},
	}
	for _, inj := range append(checktest.Injections, "x;echo INJECTED", "$(echo INJECTED)", "x`whoami`", `x'y`, "Public;Domain") {
		cases = append(cases,
			checktest.Case{Name: "profiles " + inj, Inputs: with("profiles", inj), Want: "the input profiles"},
			checktest.Case{Name: "state " + inj, Inputs: with("state", inj), Want: "the input state"},
			checktest.Case{Name: "inboundAction " + inj, Inputs: with("inboundAction", inj), Want: "the input inboundAction"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		err := run(r, f.open)
		return f.calls, err
	})
}

// FuzzInputs: any inputs either fail before a change or succeed; a failed run makes no changing call.
func FuzzInputs(f *testing.F) {
	f.Add("Domain,Private,Public", "enabled", "block", "allow", false)
	f.Add("", "disabled", "", "", true)
	f.Add("Public", "", "notConfigured", "notConfigured", false)
	f.Add("Work", "on", "deny", "drop", false)
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "x`", `x"`, true)
	f.Add("-Public", "\n", "-1", "yes", false)
	f.Fuzz(func(t *testing.T, profiles, state, in, out string, checkOnly bool) {
		for _, v := range []string{profiles, state, in, out} {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		task.Out = io.Discard
		setInputs(t, map[string]string{"profiles": profiles, "state": state, "inboundAction": in, "outboundAction": out})
		fk := newFake()
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, fk.open)
		if err != nil && len(fk.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fk.calls)
		}
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("checkOnly made the calls %v", fk.calls)
		}
	})
}
