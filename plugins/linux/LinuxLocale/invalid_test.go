// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before locale-gen, localedef or localectl runs and before any file is written.
// en_US.UTF-8 is missing on the fake Debian machine, so an accepted input would generate it.
func TestInvalid(t *testing.T) {
	base := map[string]string{"NAME": "en_US.UTF-8", "STATE": "present", "SETDEFAULT": "true"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "name is required"},
		{"name spaces", w("NAME", "   "), "name is required"},
		{"name only a newline", w("NAME", "\n"), "name is required"},
		{"name with a space", w("NAME", "en US"), "not a valid locale"},
		{"name with its charset", w("NAME", "en_US.UTF-8 UTF-8"), "not a valid locale"},
		{"name a path", w("NAME", "../../etc/passwd"), "not a valid locale"},
		{"name relative path", w("NAME", "a/b"), "not a valid locale"},
		{"name the root", w("NAME", "/"), "not a valid locale"},
		{"name a dot", w("NAME", "."), "not a valid locale"},
		{"name dot dot", w("NAME", ".."), "not a valid locale"},
		{"name two dots", w("NAME", "en_US..UTF-8"), "not a valid locale"},
		{"name empty codeset", w("NAME", "en_US.@euro"), "not a valid locale"},
		{"name empty modifier", w("NAME", "en_US@"), "not a valid locale"},
		{"name digits", w("NAME", "123"), "not a valid locale"},
		{"name a glob", w("NAME", "en_*"), "not a valid locale"},
		{"name too long", w("NAME", strings.Repeat("a", 129)), "not a valid locale"},
		{"name huge", w("NAME", strings.Repeat("a", 100000)), "not a valid locale"},
		{"name with a tab", w("NAME", "en_US\tUTF-8"), "not a valid locale"},
		{"state unknown", w("STATE", "removed"), "input state"},
		{"state injection", w("STATE", "present;echo INJECTED"), "input state"},
		{"setDefault yes", w("SETDEFAULT", "yes"), "input setDefault"},
		{"setDefault 1", w("SETDEFAULT", "1"), "input setDefault"},
		{"setDefault maybe", w("SETDEFAULT", "maybe"), "input setDefault"},
		{"setDefault on an absent locale", w("STATE", "absent"), "setDefault needs state present"},
		{"remove C", w("NAME", "C", "STATE", "absent", "SETDEFAULT", "false"), "cannot be removed"},
		{"remove POSIX", w("NAME", "POSIX", "STATE", "absent", "SETDEFAULT", ""), "cannot be removed"},
		{"remove C.utf8", w("NAME", "c.utf8", "STATE", "absent", "SETDEFAULT", ""), "cannot be removed"},
	}
	cases = append(cases, negtest.Inject("NAME", base, "not a valid locale")...)
	cases = append(cases, negtest.Inject("NAME", negtest.With(base, "STATE", "absent", "SETDEFAULT", ""), "not a valid locale")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		root := filepath.Join(dir, "root")
		f := machineAt(t, root, debianFiles(), "locale", "locale-gen", "localedef", "localectl")
		return root, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, f.sys(true))
			return r.Changed, f.calls, err
		}
	})
}

// FuzzInputs: any inputs either succeed or fail, never panic, and a failure changes nothing.
func FuzzInputs(f *testing.F) {
	f.Add("en_US.UTF-8", "present", "true")
	f.Add("de_DE@euro", "absent", "")
	f.Add("C", "absent", "false")
	f.Add("", "", "")
	f.Add("x;echo INJECTED", "present", "yes")
	f.Add("$(echo INJECTED)", "removed", "1")
	f.Add("-x", "present", "")
	f.Add("../../etc/passwd", "absent", "")
	f.Add("en_US.UTF-8", "absent", "true")
	f.Add("xx_YY.UTF-8", "present", "")
	f.Fuzz(func(t *testing.T, name, state, setDefault string) {
		for k, v := range map[string]string{"NAME": name, "STATE": state, "SETDEFAULT": setDefault} {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
			t.Setenv("INPUT_"+k, v)
		}
		task.Out = io.Discard
		fk := machine(t, debianFiles(), "locale", "locale-gen", "localedef")
		before := read(t, fk, "etc/locale.gen")
		r := &task.Run{}
		err := run(r, fk.sys(true))
		if err != nil {
			if len(fk.calls) != 0 || read(t, fk, "etc/locale.gen") != before || exists(filepath.Join(fk.root, "etc", "default", "locale")) {
				t.Fatalf("error %v after changing calls %q", err, fk.calls)
			}
			return
		}
		if !validName.MatchString(task.Input("name")) {
			t.Fatalf("accepted the name %q", name)
		}
	})
}
