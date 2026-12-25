// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
	"minzo.dev/plugins/windows/internal/dism"
)

// TestInvalidInputs: the /Get-Features read is allowed; enable and disable are the changing calls.
func TestInvalidInputs(t *testing.T) {
	cases := []checktest.Case{
		{"name missing", map[string]string{}, "the input name is required"},
		{"name empty", map[string]string{"name": ""}, "the input name is required"},
		{"name spaces", map[string]string{"name": "   "}, "the input name is required"},
		{"name newline only", map[string]string{"name": "\n"}, "the input name is required"},
		{"name commas only", map[string]string{"name": " , ,"}, "the input name is required"},
		{"one name of two unknown", map[string]string{"name": "TelnetClient\nNope"}, "the input name holds Nope, which is not an optional feature"},
		{"absent unknown", map[string]string{"name": "Nope", "state": "absent"}, "the input name holds Nope"},
		{"name with a space", map[string]string{"name": "Telnet Client"}, "the input name"},
		{"name as an option", map[string]string{"name": "/All"}, "the input name"},
		{"name with a wildcard", map[string]string{"name": "Telnet*"}, "the input name"},
		{"name too long", map[string]string{"name": strings.Repeat("a", 256)}, "the input name"},
		{"state unknown", map[string]string{"name": "TelnetClient", "state": "enabled"}, "the input state"},
		{"state empty word", map[string]string{"name": "TelnetClient", "state": "present absent"}, "the input state"},
		{"includeParent yes", map[string]string{"name": "TelnetClient", "includeParent": "yes"}, "the input includeParent"},
		{"includeParent 1", map[string]string{"name": "TelnetClient", "includeParent": "1"}, "the input includeParent"},
		{"source with a new line", map[string]string{"name": "TelnetClient", "source": `D:\sources` + "\n" + `\\evil\share`}, "the input source"},
		{"source with a tab", map[string]string{"name": "TelnetClient", "source": "D:\\a\tb"}, "the input source"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "name " + p, Inputs: map[string]string{"name": p}, Want: "the input name"},
			checktest.Case{Name: "absent name " + p, Inputs: map[string]string{"name": p, "state": "absent"}, Want: "the input name"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		err := run(r, func() (dism.System, error) { return f, nil })
		return f.calls, err
	})
}

// FuzzInputs: no panic; an error leaves no changing call; checkOnly never changes; a run that succeeds
// is followed by a second one that changes nothing; every call DISM gets is one plain argument per value.
func FuzzInputs(f *testing.F) {
	for _, s := range [][4]string{
		{"TelnetClient", "present", "false", ""},
		{"NetFx3\nTFTP", "", "true", `D:\sources\sxs`},
		{"Microsoft-Windows-Subsystem-Linux", "absent", "", ""},
		{"", "", "", ""},
		{"\n", "present", "", ""},
		{"-All", "", "", ""},
		{"/All", "", "", ""},
		{"x;echo INJECTED", "", "", ""},
		{"$(echo INJECTED)", "", "", "$(echo INJECTED)"},
		{"Telnet`", "present`", "true`", "x`"},
		{"TelnetClient|calc", "", "", "a|b"},
		{"TelnetClient&echo INJECTED", "", "", ""},
		{"TelnetClient", "gone", "yes", "a\nb"},
		{"telnetclient,TELNETCLIENT", "", "", ""},
	} {
		f.Add(s[0], s[1], s[2], s[3], false)
		f.Add(s[0], s[1], s[2], s[3], true)
	}
	f.Fuzz(func(t *testing.T, name, state, parent, source string, checkOnly bool) {
		in := map[string]string{"name": name, "state": state, "includeParent": parent, "source": source}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		task.Out = io.Discard
		setInputs(t, in)
		fk := newFake()
		err := run(&task.Run{CheckOnly: checkOnly}, func() (dism.System, error) { return fk, nil })
		if (err != nil || checkOnly) && len(fk.calls) > 0 {
			t.Fatalf("err %v checkOnly %v, calls %q", err, checkOnly, fk.calls)
		}
		for _, c := range fk.calls {
			if strings.ContainsFunc(c, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
				t.Fatalf("control character in call %q", c)
			}
		}
		if err != nil || checkOnly {
			return
		}
		fk.calls = nil
		r := &task.Run{}
		if err := run(r, func() (dism.System, error) { return fk, nil }); err != nil || r.Changed || len(fk.calls) > 0 {
			t.Fatalf("second run: err %v changed %v calls %q", err, r.Changed, fk.calls)
		}
	})
}
