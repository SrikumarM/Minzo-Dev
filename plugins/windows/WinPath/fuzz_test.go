// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// FuzzInputs tries any inputs and any current value: no panic; an error sets nothing; checkOnly sets
// nothing and agrees with a real run; after a real run every element is there (present) or gone
// (absent), the other entries keep their text and order, and a second run changes nothing.
func FuzzInputs(f *testing.F) {
	seeds := []struct{ name, elements, state, scope, cur string }{
		{"", "C:\\tools\n%SystemRoot%\\bin", "", "", `%SystemRoot%\system32;C:\x`},
		{"MZ_TEST_PATH", `C:\x`, "absent", "user", `C:\X\;C:\y;c:\x`},
		{"MZ_TEST_PATH", `C:\x`, "present", "user", ""},
		{"", `C:\a;`, "", "", `C:\a;;`},
		{"", "\n", "", "", `C:\a`},
		{"", "bin", "", "", `C:\a`},
		{"", `-x`, "", "", ``},
		{"", `C:\a;echo INJECTED`, "", "", ``},
		{"", `$(echo INJECTED)`, "absent", "", `$(echo INJECTED);C:\a`},
		{"A=B", "C:\\a`", "present|x", "machine&x", ``},
		{"", "C:\\a\x00", "", "", ``},
		{"", `C:\a\..\b`, "", "", ``},
		{"", `\\?\C:\x`, "", "", ``},
		{"", `C:`, "", "", `C:\`},
		{"", `C:\`, "absent", "", `C:\;C:`},
		{"", `C:\a`, "absent", "", `C:\a;%X%\b`},
	}
	for _, s := range seeds {
		f.Add(s.name, s.elements, s.state, s.scope, s.cur, true, false)
		f.Add(s.name, s.elements, s.state, s.scope, s.cur, false, true)
	}
	task.Out = io.Discard
	f.Fuzz(func(t *testing.T, name, elements, state, scope, cur string, found, checkOnly bool) {
		in := inputs(map[string]string{"name": name, "elements": elements, "state": state, "scope": scope})
		vars := func() map[string]fakeVar {
			m := map[string]fakeVar{}
			if found {
				n := strings.ToLower(strings.TrimSpace(name))
				if n == "" {
					n = "path"
				}
				m[n] = fakeVar{cur, false}
			}
			return m
		}
		env := &fakeEnv{vars: vars()}
		open := func(string, bool) (envStore, error) { return env, nil }
		bc := func() error { return nil }

		check := &task.Run{CheckOnly: true}
		checkErr := run(check, in, open, bc)
		if len(env.sets) > 0 || (checkErr != nil && check.Changed) {
			t.Fatalf("checkOnly: err %v changed %v sets %v", checkErr, check.Changed, env.sets)
		}
		if checkOnly {
			return
		}
		r := &task.Run{}
		err := run(r, in, open, bc)
		if (err == nil) != (checkErr == nil) {
			t.Fatalf("checkOnly error %v, real run error %v", checkErr, err)
		}
		if err != nil {
			if r.Changed || len(env.sets) > 0 {
				t.Fatalf("an error (%v) with changed %v, sets %v", err, r.Changed, env.sets)
			}
			return
		}
		if r.Changed != check.Changed || r.Changed != (len(env.sets) == 1) {
			t.Fatalf("checkOnly changed %v, real run changed %v, sets %v", check.Changed, r.Changed, env.sets)
		}
		s, _ := parse(in)
		after, expand, _, _ := env.Get(s.name)
		if found && s.state == "absent" && expand {
			t.Fatalf("removing made the plain string %q expandable", cur)
		}
		listed := map[string]bool{}
		for _, e := range s.elements {
			listed[key(e)] = true
		}
		have := map[string]bool{}
		var others []string
		for _, p := range strings.Split(after, ";") {
			if blank := strings.TrimSpace(p) == ""; blank || !listed[key(p)] {
				others = append(others, p)
			} else {
				have[key(p)] = true
			}
		}
		for _, e := range s.elements {
			if have[key(e)] != (s.state == "present") {
				t.Fatalf("%s %q: value %q", s.state, e, after)
			}
		}
		switch {
		case !found || !r.Changed:
		case s.state == "present" && !strings.HasPrefix(after, cur):
			t.Fatalf("present changed the old entries: %q became %q", cur, after)
		case s.state == "absent":
			var was []string
			for _, p := range strings.Split(cur, ";") {
				if strings.TrimSpace(p) == "" || !listed[key(p)] {
					was = append(was, p)
				}
			}
			if strings.Join(was, ";") != strings.Join(others, ";") {
				t.Fatalf("absent changed the other entries: %q became %q", cur, after)
			}
		}
		again := &task.Run{}
		if err := run(again, in, open, bc); err != nil || again.Changed {
			t.Fatalf("second run: %v, changed %v; value %q", err, again.Changed, after)
		}
	})
}
