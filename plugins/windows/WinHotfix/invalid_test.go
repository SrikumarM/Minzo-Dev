// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: reads (Get-Packages, Get-PackageInfo, expand) are allowed; Add-Package and Remove-Package
// are the changing calls.
func TestInvalidInputs(t *testing.T) {
	dir := files(t)
	cab := filepath.Join(dir, "a.cab")
	cases := []checktest.Case{
		{"nothing given", map[string]string{}, "the input source is required when state is present"},
		{"source spaces", map[string]string{"source": "   "}, "the input source is required"},
		{"source newline only", map[string]string{"source": "\n"}, "the input source is required"},
		{"absent with nothing", map[string]string{"state": "absent"}, "the input hotfixIdentifier or hotfixKb is required when state is absent"},
		{"absent with only a source", map[string]string{"state": "absent", "source": cab}, "the input hotfixIdentifier or hotfixKb is required"},
		{"source relative", map[string]string{"source": "a.cab"}, "the input source"},
		{"source dot dot", map[string]string{"source": dir + "/../a.cab"}, "the input source"},
		{"source root", map[string]string{"source": string(filepath.Separator)}, "the input source"},
		{"source device", map[string]string{"source": `\\.\PhysicalDrive0`}, "the input source"},
		{"source new line", map[string]string{"source": cab + "\nx.msu"}, "the input source"},
		{"source not an update", map[string]string{"source": filepath.Join(dir, "setup.exe")}, "the input source is"},
		{"source without extension", map[string]string{"source": filepath.Join(dir, "update")}, "give an .msu or .cab update file"},
		{"source option", map[string]string{"source": "-x.cab"}, "the input source"},
		{"state unknown", map[string]string{"source": cab, "state": "installed"}, "the input state"},
		{"kb words", map[string]string{"source": cab, "hotfixKb": "KB 5034441"}, "the input hotfixKb"},
		{"kb letters", map[string]string{"source": cab, "hotfixKb": "KBabc"}, "the input hotfixKb"},
		{"kb negative", map[string]string{"hotfixKb": "-1", "state": "absent"}, "the input hotfixKb"},
		{"kb huge", map[string]string{"hotfixKb": "KB99999999999", "state": "absent"}, "the input hotfixKb"},
		{"kb wildcard", map[string]string{"hotfixKb": "KB*", "state": "absent"}, "the input hotfixKb"},
		{"identifier option", map[string]string{"hotfixIdentifier": "/All", "state": "absent"}, "the input hotfixIdentifier"},
		{"identifier dash", map[string]string{"hotfixIdentifier": "-Package_for_KB1", "state": "absent"}, "the input hotfixIdentifier"},
		{"identifier space", map[string]string{"hotfixIdentifier": "Package for KB1", "state": "absent"}, "the input hotfixIdentifier"},
		{"identifier new line", map[string]string{"hotfixIdentifier": "Package_for_KB1\nPackage_for_KB2", "state": "absent"}, "the input hotfixIdentifier"},
		{"identifier wildcard", map[string]string{"hotfixIdentifier": "Package_for_*", "state": "absent"}, "the input hotfixIdentifier"},
		{"identifier too long", map[string]string{"hotfixIdentifier": strings.Repeat("a", 401), "state": "absent"}, "the input hotfixIdentifier"},
		{"identifier not in the file", map[string]string{"hotfixIdentifier": idOther + "x", "source": cab}, "the input hotfixIdentifier is"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "identifier " + p, Inputs: map[string]string{"hotfixIdentifier": p, "state": "absent"}, Want: "the input hotfixIdentifier"},
			checktest.Case{Name: "kb " + p, Inputs: map[string]string{"hotfixKb": p, "state": "absent"}, Want: "the input hotfixKb"},
			checktest.Case{Name: "source " + p, Inputs: map[string]string{"source": p + ".msu"}, Want: "the input source"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake(dir)
		err := run(r, func() (hotfixSystem, error) { return f, nil })
		return f.calls, err
	})
}

// FuzzInputs: no panic; an error leaves no changing call; checkOnly never changes; a run that succeeds
// is followed by a second one that changes nothing; no call holds a control character.
func FuzzInputs(f *testing.F) {
	for _, s := range [][4]string{
		{"", "", "a.cab", "present"},
		{"", "KB5034763", "lcu.msu", ""},
		{idOther, "", "gone.cab", "present"},
		{"", "KB5011048", "", "absent"},
		{"", "5034584", "", "absent"},
		{idA, "", "lcu.msu", ""},
		{"", "", "wim.msu", ""},
		{"", "KB5040000", "wim.msu", ""},
		{"", "", "", ""},
		{"-x", "-1", "-x.cab", "absent"},
		{"x;echo INJECTED", "$(echo INJECTED)", "x`.msu", "present`"},
		{"a|b", "KB1&echo", "..\\a.cab", "gone"},
		{"\n", "\n", "\n", "\n"},
	} {
		f.Add(s[0], s[1], s[2], s[3], false)
		f.Add(s[0], s[1], s[2], s[3], true)
	}
	f.Fuzz(func(t *testing.T, id, kb, source, state string, checkOnly bool) {
		in := map[string]string{"hotfixIdentifier": id, "hotfixKb": kb, "state": state}
		for _, v := range []string{id, kb, source, state} {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		dir := files(t)
		// A plain file name is one of the fake's files; anything else is given as it is.
		in["source"] = source
		if source != "" && !strings.ContainsAny(source, `/\`) {
			in["source"] = filepath.Join(dir, source)
		}
		if s := strings.TrimSpace(in["source"]); strings.HasPrefix(s, `\\`) || strings.HasPrefix(s, "//") {
			t.Skip("a UNC source would make the stat reach out to a host the fuzzer made up")
		}
		task.Out = io.Discard
		setInputs(t, in)
		fk := newFake(dir)
		err := run(&task.Run{CheckOnly: checkOnly}, func() (hotfixSystem, error) { return fk, nil })
		if (err != nil || checkOnly) && len(fk.calls) > 0 {
			t.Fatalf("err %v checkOnly %v, calls %q", err, checkOnly, fk.calls)
		}
		for _, c := range append(fk.calls, fk.reads...) {
			if strings.ContainsFunc(c, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
				t.Fatalf("control character in call %q", c)
			}
		}
		// shortcut: an .msu without a .cab cannot show which package it installs, so the fake cannot tell
		// whether a given name came true; the unit tests cover that file with the right name.
		if err != nil || checkOnly || source == "wim.msu" {
			return
		}
		fk.calls = nil
		r := &task.Run{}
		if err := run(r, func() (hotfixSystem, error) { return fk, nil }); err != nil || r.Changed || len(fk.calls) > 0 {
			t.Fatalf("second run: err %v changed %v calls %q", err, r.Changed, fk.calls)
		}
	})
}
