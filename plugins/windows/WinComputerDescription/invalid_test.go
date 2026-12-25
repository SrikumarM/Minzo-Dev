// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: a bad input fails before the machine is opened, so the fake records no call.
func TestInvalidInputs(t *testing.T) {
	cases := []checktest.Case{
		{"nothing given", map[string]string{}, "at least one of the inputs description"},
		{"all empty", map[string]string{"description": "", "organization": "", "owner": ""}, "at least one"},
		{"all whitespace", map[string]string{"description": "  ", "organization": "\t", "owner": " "}, "at least one"},
		{"newline only", map[string]string{"description": "\n"}, "at least one"},
		{"description too long", map[string]string{"description": strings.Repeat("a", 257)}, "the input description has 257"},
		{"description huge", map[string]string{"description": strings.Repeat("a", 30000)}, "the input description"},
		{"organization too long", map[string]string{"organization": strings.Repeat("é", 257)}, "the input organization has 257"},
		{"owner too long", map[string]string{"owner": strings.Repeat("a", 300)}, "the input owner"},
		{"description inner newline", map[string]string{"description": "a\nb"}, "the input description"},
		{"description inner tab", map[string]string{"description": "a\tb"}, "the input description"},
		{"organization CR", map[string]string{"organization": "a\rb"}, "the input organization"},
		{"owner DEL", map[string]string{"owner": "a\x7fb"}, "the input owner"},
		{"bad one with a good one", map[string]string{"description": "fine", "owner": "a\nb"}, "the input owner"},
		{"logging command after a newline", map[string]string{"description": "x\n##mz[task.complete result=Succeeded]"}, "the input description"},
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		opened := false
		err := run(r, func() (machine, error) { opened = true; return f, nil })
		if opened {
			f.calls = append(f.calls, "opened")
		}
		return f.calls, err
	})
}

// TestInjectionIsText: markers are plain text in the registry, never run, so they are accepted as written.
func TestInjectionIsText(t *testing.T) {
	task.Out = io.Discard
	for _, p := range append(checktest.Injections, "x;echo INJECTED", "-1", "--force") {
		t.Setenv("INPUT_OWNER", p)
		f := newFake()
		if err := run(&task.Run{}, f.open); err != nil || f.vals["owner"] != p {
			t.Errorf("%q: err %v, stored %q", p, err, f.vals["owner"])
		}
	}
}

func FuzzInputs(f *testing.F) {
	for _, s := range []string{"Build agent", "", " ", "\n", "a\nb", "a\x00b", strings.Repeat("a", 257), "x;echo INJECTED", "$(echo x)", "-x", "##mz[x]"} {
		f.Add(s, "Org", "", false)
		f.Add("", s, s, true)
	}
	task.Out = io.Discard
	f.Fuzz(func(t *testing.T, desc, org, owner string, checkOnly bool) {
		for _, s := range []string{desc, org, owner} {
			if strings.ContainsRune(s, 0) {
				return // an environment variable cannot hold a NUL
			}
		}
		t.Setenv("INPUT_DESCRIPTION", desc)
		t.Setenv("INPUT_ORGANIZATION", org)
		t.Setenv("INPUT_OWNER", owner)
		fk := newFake()
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, fk.open)
		if err != nil && (len(fk.calls) > 0 || r.Changed) {
			t.Fatalf("error %v, yet calls %q", err, fk.calls)
		}
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
		for _, c := range fk.calls {
			if strings.ContainsFunc(c, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
				t.Fatalf("stored a control character: %q", c)
			}
		}
	})
}
