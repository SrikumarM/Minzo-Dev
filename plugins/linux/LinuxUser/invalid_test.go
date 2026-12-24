// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before useradd, usermod, userdel or chpasswd runs; the fake records every
// command. carol does not exist, so an accepted input would create her.
func TestInvalid(t *testing.T) {
	base := map[string]string{"NAME": "carol", "UID": "1500", "GROUP": "web", "GROUPS": "adm", "SHELL": "/bin/bash", "HOME": "/home/carol"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "name is required"},
		{"name spaces", w("NAME", "   "), "name is required"},
		{"name only a newline", w("NAME", "\n"), "name is required"},
		{"name with a space", w("NAME", "car ol"), "not valid"},
		{"name with a colon", w("NAME", "a:b"), "not valid"},
		{"name with a slash", w("NAME", "../root"), "not valid"},
		{"name too long", w("NAME", strings.Repeat("a", 33)), "not valid"},
		{"uid a word", w("UID", "abc"), "input uid"},
		{"uid a fraction", w("UID", "1.5"), "input uid"},
		{"uid negative", w("UID", "-1"), "input uid"},
		{"uid 25 digits", w("UID", strings.Repeat("9", 25)), "input uid"},
		{"state unknown", w("STATE", "locked"), "input state"},
		{"group with a colon", w("GROUP", "web:adm"), "input group"},
		{"group with a space", w("GROUP", "web adm"), "group web adm does not exist"},
		{"group missing", w("GROUP", "nope"), "group nope does not exist"},
		{"group injection", w("GROUP", "x;echo INJECTED"), "does not exist"},
		{"group like an option", w("GROUP", "-x"), "does not exist"},
		{"groups with a missing one", w("GROUPS", "adm, nope"), "group nope does not exist"},
		{"groups injection", w("GROUPS", "adm,$(echo INJECTED)"), "does not exist"},
		{"groups like an option", w("GROUPS", "--x"), "does not exist"},
		{"shell relative", w("SHELL", "bash"), "input shell"},
		{"shell with dot dot", w("SHELL", "/bin/../tmp/sh"), "input shell"},
		{"shell injection", w("SHELL", "x;echo INJECTED"), "input shell"},
		{"shell like an option", w("SHELL", "-x"), "input shell"},
		{"shell with a newline", w("SHELL", "/bin/sh\nroot"), "input shell"},
		{"shell with a colon", w("SHELL", "/bin/sh:0"), "input shell"},
		{"home relative", w("HOME", "home/carol"), "input home"},
		{"home with dot dot", w("HOME", "/home/../etc"), "input home"},
		{"home like an option", w("HOME", "--x"), "input home"},
		{"comment with a colon", w("COMMENT", "a:0:0"), "input comment"},
		{"comment with a newline", w("COMMENT", "a\nroot::0:0::/:/bin/sh"), "input comment"},
		{"passwordHash with a colon", w("PASSWORDHASH", "$6$a:b"), "input passwordHash"},
		{"passwordHash with a newline", w("PASSWORDHASH", "$6$a\nroot:x"), "input passwordHash"},
	}
	for _, b := range []string{"APPENDGROUPS", "CREATEHOME", "SYSTEM", "REMOVEHOME"} {
		for _, v := range []string{"yes", "1", "maybe"} {
			cases = append(cases, negtest.Case{b + " " + v, w(b, v), "not true or false"})
		}
	}
	cases = append(cases, negtest.Inject("NAME", base, "not valid")...)
	cases = append(cases, negtest.Inject("NAME", negtest.With(base, "STATE", "absent"), "not valid")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		root, f := fakeRoot(t), &fake{}
		return root, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, root, f.run)
			return r.Changed, f.calls, err
		}
	})
}
