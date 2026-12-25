// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: a bad input fails before the policy is opened, or before Set, so the fake records no call.
func TestInvalidInputs(t *testing.T) {
	sub := func(v string) map[string]string { return map[string]string{"subcategory": v, "auditType": "success"} }
	typ := func(v string) map[string]string { return map[string]string{"subcategory": "Logon", "auditType": v} }
	cases := []checktest.Case{
		{"nothing given", map[string]string{}, "give the input category or the input subcategory"},
		{"only auditType", map[string]string{"auditType": "success"}, "give the input category or the input subcategory"},
		{"both given", map[string]string{"category": "Logon/Logoff", "subcategory": "Logon", "auditType": "success"}, "one of them"},
		{"subcategory spaces", sub("   "), "give the input category"},
		{"subcategory newline only", sub("\n"), "give the input category"},
		{"subcategory unknown", sub("Everything"), "the input subcategory"},
		{"category name as subcategory", sub("Logon/Logoff"), "the input subcategory"},
		{"subcategory name as category", map[string]string{"category": "Logon", "auditType": "success"}, "the input category"},
		{"subcategory inner newline", sub("Logon\nLogoff"), "the input subcategory"},
		{"subcategory tab", sub("Logon\tx"), "the input subcategory"},
		{"subcategory huge", sub(strings.Repeat("a", 5000)), "the input subcategory"},
		{"GUID one brace", sub("{0CCE9215-69AE-11D9-BED3-505054503030"), "the input subcategory"},
		{"GUID short", sub("{0CCE9215-69AE-11D9-BED3-50505450303}"), "the input subcategory"},
		{"GUID not hex", sub("{0CCE921G-69AE-11D9-BED3-505054503030}"), "the input subcategory"},
		{"starts with a dash", sub("-Logon"), "the input subcategory"},
		{"slash option", sub("/subcategory:Logon"), "the input subcategory"},
		{"category bad", map[string]string{"category": "x;echo INJECTED", "auditType": "success"}, "the input category"},
		{"auditType missing", map[string]string{"subcategory": "Logon"}, "the input auditType is required"},
		{"auditType spaces", typ("  "), "the input auditType is required"},
		{"auditType newline only", typ("\n"), "the input auditType is required"},
		{"auditType commas only", typ(",,"), "the input auditType is required"},
		{"auditType unknown", typ("all"), "the input auditType"},
		{"auditType bool", typ("yes"), "the input auditType"},
		{"auditType number", typ("1"), "the input auditType"},
		{"auditType negative", typ("-1"), "the input auditType"},
		{"auditType none with success", typ("none,success"), "cannot hold none"},
		{"auditType injection", typ("success;echo INJECTED"), "the input auditType"},
	}
	for _, inj := range append(checktest.Injections, "x;echo INJECTED", "$(echo INJECTED)", "x`whoami`", `x'y`, "x\x00y") {
		cases = append(cases, checktest.Case{Name: "subcategory " + inj, Inputs: sub(inj), Want: "the input subcategory"},
			checktest.Case{Name: "auditType " + inj, Inputs: typ(inj), Want: "the input auditType"})
	}
	// The environment cannot hold a NUL byte; drop those cases where Setenv would fail.
	kept := cases[:0]
	for _, c := range cases {
		nul := false
		for _, v := range c.Inputs {
			nul = nul || strings.ContainsRune(v, 0)
		}
		if !nul {
			kept = append(kept, c)
		}
	}
	checktest.Run(t, kept, func(r *task.Run) ([]string, error) {
		f := newFake()
		f.bits[logon] = 3
		err := run(r, f.open)
		return f.calls, err
	})
}

// FuzzInputs: any inputs either fail before a change or succeed; a failed run makes no changing call.
func FuzzInputs(f *testing.F) {
	f.Add("", "Logon", "success,failure", false)
	f.Add("Account Logon", "", "none", true)
	f.Add("Logon/Logoff", "Logon", "success", false)
	f.Add("", "{0CCE9215-69AE-11D9-BED3-505054503030", "failure", false)
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "none,success", false)
	f.Add("", "-Logon", "yes", true)
	f.Add("\n", "Logon\nLogoff", "1", false)
	f.Fuzz(func(t *testing.T, cat, sub, typ string, checkOnly bool) {
		for _, v := range []string{cat, sub, typ} {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		task.Out = io.Discard
		setInputs(t, map[string]string{"category": cat, "subcategory": sub, "auditType": typ})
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
