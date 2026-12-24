// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before the tool changes anything; the fake records every changing call.
func TestInvalid(t *testing.T) {
	base := map[string]string{"NAME": "mz", "PATH": "/opt/c", "LINK": "/usr/local/bin/mz", "PRIORITY": "30", "STATE": "selected"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "name is required"},
		{"name spaces", w("NAME", "   "), "name is required"},
		{"name only a newline", w("NAME", "\n"), "name is required"},
		{"name with a space", w("NAME", "my java"), "input name"},
		{"name with a slash", w("NAME", "../../etc/passwd"), "input name"},
		{"name dot", w("NAME", "."), "input name"},
		{"name dots", w("NAME", ".."), "input name"},
		{"name too long", w("NAME", strings.Repeat("a", 256)), "input name"},
		{"path missing", w("PATH", ""), "input path is required"},
		{"path spaces", w("PATH", "  "), "input path is required"},
		{"path missing for absent", w("PATH", "", "LINK", "", "PRIORITY", "", "STATE", "absent"), "input path is required"},
		{"path relative", w("PATH", "opt/c"), "input path"},
		{"path dot relative", w("PATH", "./c"), "input path"},
		{"path with ..", w("PATH", "/opt/../opt/c"), "input path"},
		{"path root", w("PATH", "/"), "input path"},
		{"path trailing slash", w("PATH", "/opt/"), "input path"},
		{"path double slash", w("PATH", "//opt/c"), "input path"},
		{"path tab", w("PATH", "/opt/\tc"), "input path"},
		{"path does not exist", w("PATH", "/opt/nope"), "input path /opt/nope does not exist"},
		{"path with auto", w("LINK", "", "PRIORITY", "", "STATE", "auto"), "input path is not used"},
		{"link relative", w("LINK", "usr/bin/mz"), "input link"},
		{"link with ..", w("LINK", "/usr/bin/../mz"), "input link"},
		{"link root", w("LINK", "/"), "input link"},
		{"link same as path", w("LINK", "/opt/c"), "input link must differ"},
		{"link with absent", w("PRIORITY", "", "STATE", "absent"), "input link is not used"},
		{"link with auto", w("PATH", "", "PRIORITY", "", "STATE", "auto"), "input link is not used"},
		{"priority with absent", w("LINK", "", "STATE", "absent"), "input priority is not used"},
		{"priority word", w("PRIORITY", "abc"), "input priority"},
		{"priority negative", w("PRIORITY", "-1"), "input priority"},
		{"priority fraction", w("PRIORITY", "1.5"), "input priority"},
		{"priority huge", w("PRIORITY", strings.Repeat("9", 25)), "input priority"},
		{"priority injection", w("PRIORITY", "1;echo INJECTED"), "input priority"},
		{"state unknown", w("STATE", "installed"), "input state"},
		{"state injection", w("STATE", "auto;echo INJECTED"), "input state"},
		{"new group without link", w("NAME", "mznew", "LINK", ""), "input link is needed"},
		{"auto on a missing group", w("NAME", "mznew", "PATH", "", "LINK", "", "PRIORITY", "", "STATE", "auto"), "does not exist"},
	}
	cases = append(cases, negtest.Inject("NAME", base, "input name")...)
	cases = append(cases, negtest.Inject("PATH", base, "input path")...)
	cases = append(cases, negtest.Inject("LINK", base, "input link")...)
	cases = append(cases, negtest.Inject("NAME", negtest.With(base, "LINK", "", "PRIORITY", "", "STATE", "absent"), "input name")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		s, f := machine(t, false, true)
		return f.root, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, s)
			return r.Changed, f.calls, err
		}
	})
}

// checkOnly itself is validated by task.Main; a bad value must fail there too.
func TestInvalidCheckOnly(t *testing.T) {
	t.Setenv("INPUT_CHECKONLY", "yes")
	if _, _, err := task.Bool("checkOnly"); err == nil || !strings.Contains(err.Error(), "checkOnly") {
		t.Errorf("err %v", err)
	}
}

// FuzzInputs: any inputs either succeed or fail, never panic, and never change anything after an error.
func FuzzInputs(f *testing.F) {
	f.Add("mz", "/opt/c", "/usr/local/bin/mz", "30", "selected", "false")
	f.Add("mznew", "/opt/a", "", "", "present", "true")
	f.Add("mz", "", "", "", "auto", "")
	f.Add("mz", "/opt/a", "", "", "absent", "")
	f.Add("-x", "/opt/c", "/usr/bin/x", "-1", "selected", "yes")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "`echo INJECTED`", "abc", "installed", "maybe")
	f.Add("..", "/opt/../c", "/", "99999999999999999999", "AUTO", "TRUE")
	f.Add("mz", "/opt/c\necho INJECTED", "x|y", "1", "absent", "false")
	f.Fuzz(func(t *testing.T, name, p, link, prio, state, checkOnly string) {
		task.Out = io.Discard
		in := map[string]string{"NAME": name, "PATH": p, "LINK": link, "PRIORITY": prio, "STATE": state, "CHECKONLY": checkOnly}
		for k, v := range in {
			if err := os.Setenv("INPUT_"+k, v); err != nil {
				return // the environment cannot hold a NUL byte, so the agent never passes one
			}
		}
		defer func() {
			for k := range in {
				os.Unsetenv("INPUT_" + k)
			}
		}()
		s, fk := machine(t, false, true)
		co, _, err := task.Bool("checkOnly")
		if err != nil {
			return // task.Main fails before run
		}
		r := &task.Run{CheckOnly: co}
		err = run(r, s)
		// The fake's changes never fail, so every error comes before the first change.
		if err != nil && len(fk.calls) != 0 {
			t.Fatalf("calls %q after error %v", fk.calls, err)
		}
		if co && len(fk.calls) != 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
	})
}
