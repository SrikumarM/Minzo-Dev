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

// Every bad input fails before anything runs but status; the fake records every other call, and the
// fake machine's folder is watched for changes.
func TestInvalid(t *testing.T) {
	base := map[string]string{"NAME": "web", "STATE": "started", "ENABLED": "true", "RUNLEVELS": "2,3", "SLEEP": "1",
		"ARGUMENTS": "--fast", "DAEMONIZE": "false"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "input name is required"},
		{"name spaces", w("NAME", "   "), "input name is required"},
		{"name only a newline", w("NAME", "\n"), "input name is required"},
		{"name with a space", w("NAME", "my web"), "input name"},
		{"name with a slash", w("NAME", "../../bin/sh"), "input name"},
		{"name absolute", w("NAME", "/etc/init.d/web"), "input name"},
		{"name dot", w("NAME", "."), "input name"},
		{"name dots", w("NAME", ".."), "input name"},
		{"name hidden", w("NAME", ".web"), "input name"},
		{"name with ..", w("NAME", "a..b"), "input name"},
		{"name too long", w("NAME", strings.Repeat("a", 256)), "input name"},
		{"name with a tab", w("NAME", "web\tx"), "input name"},
		{"nothing to do", w("STATE", "", "ENABLED", "", "RUNLEVELS", ""), "nothing to do"},
		{"state unknown", w("STATE", "running"), "input state"},
		{"state injection", w("STATE", "started;echo INJECTED"), "input state"},
		{"enabled yes", w("ENABLED", "yes"), "input enabled"},
		{"enabled 1", w("ENABLED", "1"), "input enabled"},
		{"runlevels without enabled", w("ENABLED", ""), "input runlevels needs enabled"},
		{"runlevel 7", w("RUNLEVELS", "7"), "input runlevels"},
		{"runlevel word", w("RUNLEVELS", "two"), "input runlevels"},
		{"runlevel negative", w("RUNLEVELS", "-1"), "input runlevels"},
		{"runlevel injection", w("RUNLEVELS", "3;echo INJECTED"), "input runlevels"},
		{"runlevel space", w("RUNLEVELS", "3 5"), "input runlevels"},
		{"runlevel dollar", w("RUNLEVELS", "$(echo 3)"), "input runlevels"},
		{"sleep word", w("SLEEP", "abc"), "input sleep"},
		{"sleep negative", w("SLEEP", "-1"), "input sleep"},
		{"sleep too long", w("SLEEP", "3601"), "input sleep"},
		{"sleep huge", w("SLEEP", strings.Repeat("9", 25)), "input sleep"},
		{"sleep fraction", w("SLEEP", "1.5"), "input sleep"},
		{"sleep injection", w("SLEEP", "1;echo INJECTED"), "input sleep"},
		{"daemonize yes", w("DAEMONIZE", "yes"), "input daemonize"},
		{"pattern newline", w("PATTERN", "webd\necho INJECTED"), "input pattern"},
		{"pattern carriage return", w("PATTERN", "webd\recho"), "input pattern"},
		{"pattern escape", w("PATTERN", "webd\x1b[2J"), "input pattern"},
		{"pattern too long", w("PATTERN", strings.Repeat("p", 4097)), "input pattern"},
		{"arguments newline", w("ARGUMENTS", "a\necho INJECTED"), "input arguments"},
		{"arguments escape", w("ARGUMENTS", "a\x07b"), "input arguments"},
		// Conflicts that show only on this machine: still before any change.
		{"update-rc.d runlevel 0", w("RUNLEVELS", "0"), "update-rc.d can only switch"},
		{"update-rc.d runlevel 6", w("RUNLEVELS", "2,6"), "update-rc.d can only switch"},
		{"runlevel not in the LSB header", w("RUNLEVELS", "S"), "does not list in Default-Start"},
		{"no script", w("NAME", "nope"), "no script in /etc/init.d"},
	}
	cases = append(cases, negtest.Inject("NAME", base, "input name")...)
	cases = append(cases, negtest.Inject("STATE", base, "input state")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		f := newFake(t, false, "service", "update-rc.d")
		return f.root, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, f.system(true))
			return r.Changed, f.calls, err
		}
	})
}

// pattern and arguments are never given to a shell: shell punctuation in them is plain text, so they
// are taken as they are. pattern is not given to any command at all.
func TestShellTextIsPlain(t *testing.T) {
	task.Out = io.Discard
	for _, p := range negtest.Injections {
		if strings.ContainsAny(p[1], "\x00\n") {
			continue // refused above, or not possible in the environment
		}
		t.Run(p[0], func(t *testing.T) {
			setInputs(t, map[string]string{"STATE": "started", "ARGUMENTS": p[1]})
			f := newFake(t, true, "service")
			if err := run(&task.Run{}, f.system(true)); err != nil {
				t.Fatal(err)
			}
			if want := "/usr/sbin/service web start " + strings.Join(strings.Fields(p[1]), " "); strings.Join(f.calls, "|") != want {
				t.Errorf("calls %q, want %q", f.calls, want)
			}
		})
	}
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
	f.Add("web", "started", "true", "2,3", "1", "", "--fast", "false", "false")
	f.Add("web", "restarted", "", "", "0", "webd", "", "true", "true")
	f.Add("web", "", "false", "S", "", "", "", "", "")
	f.Add("nope", "stopped", "", "", "", "", "", "", "")
	f.Add("-x", "paused", "yes", "7", "-1", "a\nb", "a\nb", "maybe", "1")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "`echo INJECTED`", "3;echo", "1;echo", "x|y", "x&&y", "'", `"`)
	f.Add("..", "STARTED", "TRUE", "0,1,6", "3601", "\x1b", "\x07", "TRUE", "TRUE")
	f.Fuzz(func(t *testing.T, name, state, enabled, levels, sleep, pattern, args, daemonize, checkOnly string) {
		task.Out = io.Discard
		in := map[string]string{"NAME": name, "STATE": state, "ENABLED": enabled, "RUNLEVELS": levels, "SLEEP": sleep,
			"PATTERN": pattern, "ARGUMENTS": args, "DAEMONIZE": daemonize, "CHECKONLY": checkOnly}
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
		co, _, err := task.Bool("checkOnly")
		if err != nil {
			return // task.Main fails before run
		}
		fk := newFake(t, false, "service", "update-rc.d")
		r := &task.Run{CheckOnly: co}
		err = run(r, fk.system(true))
		// The fake's changes never fail, so every error comes before the first change.
		if err != nil && len(fk.calls) != 0 {
			t.Fatalf("calls %q after error %v", fk.calls, err)
		}
		if co && len(fk.calls) != 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
	})
}
