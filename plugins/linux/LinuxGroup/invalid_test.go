// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before groupadd, groupmod or groupdel runs; the fake records every command.
func TestInvalid(t *testing.T) {
	base := map[string]string{"NAME": "app", "GID": "1500"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "name is required"},
		{"name spaces", w("NAME", "   "), "name is required"},
		{"name only a newline", w("NAME", "\n"), "name is required"},
		{"name with a space", w("NAME", "my group"), "not valid"},
		{"name with a colon", w("NAME", "a:b"), "not valid"},
		{"name with a slash", w("NAME", "a/b"), "not valid"},
		{"name starting with a dot", w("NAME", ".."), "not valid"},
		{"name too long", w("NAME", strings.Repeat("a", 33)), "not valid"},
		{"gid a word", w("GID", "abc"), "input gid"},
		{"gid a fraction", w("GID", "1.5"), "input gid"},
		{"gid negative", w("GID", "-1"), "input gid"},
		{"gid 25 digits", w("GID", strings.Repeat("9", 25)), "input gid"},
		{"gid injection", w("GID", "1;echo INJECTED"), "input gid"},
		{"state unknown", w("STATE", "gone"), "input state"},
		{"system yes", w("SYSTEM", "yes"), "input system"},
		{"system 1", w("SYSTEM", "1"), "input system"},
		{"system maybe", w("SYSTEM", "maybe"), "input system"},
		{"local yes", w("LOCAL", "yes"), "input local"},
		{"nonUnique 1", w("NONUNIQUE", "1"), "input nonUnique"},
		{"nonUnique without gid", w("NONUNIQUE", "true", "GID", ""), "input nonUnique"},
		{"force maybe", w("FORCE", "maybe"), "input force"},
		{"gidMin a word", w("GIDMIN", "abc"), "input gidMin"},
		{"gidMin negative", w("GIDMIN", "-1"), "input gidMin"},
		{"gidMax huge", w("GIDMAX", strings.Repeat("9", 25)), "input gidMax"},
		{"gidMax injection", w("GIDMAX", "1;echo INJECTED"), "input gidMax"},
		{"gidMin over gidMax", w("GIDMIN", "10", "GIDMAX", "5"), "input gidMin"},
		{"local with nonUnique", w("LOCAL", "true", "NONUNIQUE", "true"), "input local"},
		{"local with gidMax", w("LOCAL", "true", "GIDMAX", "5"), "input local"},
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
