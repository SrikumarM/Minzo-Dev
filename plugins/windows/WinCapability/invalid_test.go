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

// TestInvalidInputs: the /Get-Capabilities read is allowed; add and remove are the changing calls.
func TestInvalidInputs(t *testing.T) {
	cases := []checktest.Case{
		{"name missing", map[string]string{}, "the input name is required"},
		{"name empty", map[string]string{"name": ""}, "the input name is required"},
		{"name spaces", map[string]string{"name": "   "}, "the input name is required"},
		{"name newline only", map[string]string{"name": "\n"}, "the input name is required"},
		{"name commas only", map[string]string{"name": " , ,"}, "the input name is required"},
		{"one name of two unknown", map[string]string{"name": "OpenSSH.Server\nNope"}, "the input name holds Nope, which matches no capability"},
		{"absent unknown", map[string]string{"name": "Nope*", "state": "absent"}, "the input name holds Nope*"},
		{"short name matching two", map[string]string{"name": "Language.Basic"}, "matches several capabilities: Language.Basic~~~en-US~0.0.1.0, Language.Basic~~~de-DE~0.0.1.0"},
		{"only a wildcard", map[string]string{"name": "*", "state": "absent"}, "the input name holds \"*\", which would match every capability"},
		{"only wildcards", map[string]string{"name": "?*?", "state": "absent"}, "would match every capability"},
		{"name with a space", map[string]string{"name": "OpenSSH Server"}, "the input name"},
		{"name as an option", map[string]string{"name": "/LimitAccess"}, "the input name"},
		{"name with a bracket", map[string]string{"name": "OpenSSH.[CS]*"}, "the input name"},
		{"name with a backslash", map[string]string{"name": `OpenSSH\Server`}, "the input name"},
		{"name too long", map[string]string{"name": strings.Repeat("a", 256)}, "the input name"},
		{"state unknown", map[string]string{"name": "OpenSSH.Server", "state": "installed"}, "the input state"},
		{"source with a tab", map[string]string{"name": "OpenSSH.Server", "source": "D:\\a\tb"}, "the input source"},
		{"disableWindowsUpdate yes", map[string]string{"name": "OpenSSH.Server", "disableWindowsUpdate": "yes"}, "the input disableWindowsUpdate"},
		{"logLevel 4", map[string]string{"name": "OpenSSH.Server", "logLevel": "4"}, "the input logLevel"},
		{"logLevel -1", map[string]string{"name": "OpenSSH.Server", "logLevel": "-1"}, "the input logLevel"},
		{"logLevel abc", map[string]string{"name": "OpenSSH.Server", "logLevel": "abc"}, "the input logLevel"},
		{"logLevel huge", map[string]string{"name": "OpenSSH.Server", "logLevel": "99999999999999999999"}, "the input logLevel"},
		{"logPath relative", map[string]string{"name": "OpenSSH.Server", "logPath": "dism.log"}, "the input logPath"},
		{"logPath dot dot", map[string]string{"name": "OpenSSH.Server", "logPath": logPath + "/../x.log"}, "the input logPath"},
		{"logPath device", map[string]string{"name": "OpenSSH.Server", "logPath": `\\.\PhysicalDrive0`}, "the input logPath"},
		{"logPath new line", map[string]string{"name": "OpenSSH.Server", "logPath": logPath + "\nx"}, "the input logPath"},
		{"logPath option", map[string]string{"name": "OpenSSH.Server", "logPath": "-x"}, "the input logPath"},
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
// is followed by a second one that changes nothing; no call holds a control character.
func FuzzInputs(f *testing.F) {
	for _, s := range [][5]string{
		{"OpenSSH.Server", "present", "", "", ""},
		{"OpenSSH.*\nRsat.*", "", "D:\\fod", "true", "2"},
		{"OpenSSH.Client~~~~0.0.1.0", "absent", "", "", "0"},
		{"Language.Basic", "", "", "", ""},
		{"*", "absent", "", "", ""},
		{"", "", "", "", ""},
		{"\n", "present", "", "", ""},
		{"-x", "", "", "", ""},
		{"/x", "", "-x", "", ""},
		{"x;echo INJECTED", "", "", "", ""},
		{"$(echo INJECTED)", "", "$(echo INJECTED)", "", ""},
		{"OpenSSH.Server`", "present`", "x`", "true`", "1`"},
		{"OpenSSH.Server|calc", "", "a|b", "", "3"},
		{"OpenSSH.Server&echo INJECTED", "", "", "", "4"},
		{"openssh.server,OPENSSH.SERVER", "", "a\nb", "yes", "-1"},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], false)
		f.Add(s[0], s[1], s[2], s[3], s[4], true)
	}
	f.Fuzz(func(t *testing.T, name, state, source, noUpdate, level string, checkOnly bool) {
		in := map[string]string{"name": name, "state": state, "source": source, "disableWindowsUpdate": noUpdate, "logLevel": level}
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
		for _, c := range append(fk.calls, fk.reads...) {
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
