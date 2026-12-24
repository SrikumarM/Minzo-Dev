// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// FuzzInputs: parse then apply on a fake, as run does. An input error comes before any choco call
// and names the input; an error from apply comes before any change; checkOnly never changes anything;
// a run that succeeds is not changed by a second run; every argument that reaches choco is free of
// control characters, and no package id or version starts with -.
func FuzzInputs(f *testing.F) {
	seeds := [][4]string{
		{"git\nvim=9.1", "present", "", ""},
		{"git", "latest", "https://feed.example.test/api/v2/", "true"},
		{"vim", "absent", "", ""},
		{"git=2.40.0", "", "", "false"},
		{"", "", "", ""},
		{"\n", "present", "", ""},
		{"-y", "", "", ""},
		{"git=--force", "", "", ""},
		{"x;echo INJECTED", "", "", ""},
		{"$(echo INJECTED)", "", "", ""},
		{"git`", "present`", "https://a.test/`", "true`"},
		{"git|calc", "", "", ""},
		{"git&echo INJECTED", "", "", ""},
		{"git\x00", "", "", ""},
		{"git", "", "https://user:pw@a.test/", ""},
		{"git", "", "..\\pkgs", ""},
		{"git", "", "C:\\", ""},
		{"git", "absent", "", "true"},
		{"git=1.0", "latest", "", ""},
		{"git\nGIT", "", "", ""},
		{"git", "", "https://a.test/;https://b.test/", "yes"},
	}
	for _, s := range seeds {
		f.Add(s[0], s[1], s[2], s[3], false)
		f.Add(s[0], s[1], s[2], s[3], true)
	}
	f.Fuzz(func(t *testing.T, names, state, source, pin string, checkOnly bool) {
		// A UNC source would make the stat in parse reach out to a host the fuzzer made up.
		if s := strings.TrimSpace(source); strings.HasPrefix(s, `\\`) || strings.HasPrefix(s, "//") {
			t.Skip()
		}
		task.Out = io.Discard
		fk := newFake()
		fk.installed["git"] = "2.40.0"
		fk.installed["vim"] = "9.0"
		fk.latest["git"] = "2.43.0"
		fk.pinned["vim"] = true
		r := &task.Run{CheckOnly: checkOnly}
		sp, err := parse(names, state, source, pin)
		if err != nil {
			if !strings.Contains(err.Error(), "the input") {
				t.Fatalf("input error without the input's name: %v", err)
			}
			return
		}
		err = apply(r, fk, sp)
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("checkOnly made changing calls %q", fk.calls)
		}
		for _, c := range fk.calls {
			args := strings.Split(c, " ")
			if strings.ContainsFunc(c, func(r rune) bool { return r < 0x20 || r == 0x7f }) || len(args) > 1 && strings.HasPrefix(args[1], "-") {
				t.Fatalf("bad call %q", c)
			}
			for i, a := range args {
				if a == "--version" && (i+1 >= len(args) || strings.HasPrefix(args[i+1], "-")) {
					t.Fatalf("bad version in call %q", c)
				}
			}
		}
		// Every choco command of this fake succeeds, so an error can only be a check made before any change.
		if err != nil && len(fk.calls) > 0 {
			t.Fatalf("error %v after changing calls %q", err, fk.calls)
		}
		if err != nil || checkOnly {
			return
		}
		fk.calls = nil
		r = &task.Run{}
		if err := apply(r, fk, sp); err != nil || r.Changed || len(fk.calls) > 0 {
			t.Fatalf("second run: err %v changed %v calls %q", err, r.Changed, fk.calls)
		}
	})
}
