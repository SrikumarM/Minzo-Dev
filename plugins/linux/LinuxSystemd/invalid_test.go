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

// Every bad input fails before systemctl changes anything; the fake records every call but show and is-enabled.
func TestInvalid(t *testing.T) {
	base := map[string]string{"NAME": "web", "STATE": "started", "ENABLED": "true", "DAEMONRELOAD": "true", "SCOPE": "system"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "input name is required"},
		{"name spaces", w("NAME", "   "), "input name is required"},
		{"name only a newline", w("NAME", "\n"), "input name is required"},
		{"name missing with masked", w("NAME", "", "STATE", "", "ENABLED", "", "MASKED", "false"), "input name is required"},
		{"name missing and nothing else", w("NAME", "", "STATE", "", "ENABLED", "", "DAEMONRELOAD", ""), "input name is required"},
		{"name with a space", w("NAME", "my unit"), "input name"},
		{"name with a slash", w("NAME", "/etc/passwd"), "input name"},
		{"name relative path", w("NAME", "../web"), "input name"},
		{"name with a tab", w("NAME", "web\tx"), "input name"},
		{"name too long", w("NAME", strings.Repeat("a", 256)), "input name"},
		{"name unicode", w("NAME", "wéb"), "input name"},
		{"nothing to do", w("STATE", "", "ENABLED", "", "DAEMONRELOAD", ""), "nothing to do"},
		{"state unknown", w("STATE", "paused"), "input state"},
		{"state injection", w("STATE", "started;echo INJECTED"), "input state"},
		{"state with a newline", w("STATE", "started\nstopped"), "input state"},
		{"enabled yes", w("ENABLED", "yes"), "input enabled"},
		{"enabled 1", w("ENABLED", "1"), "input enabled"},
		{"enabled injection", w("ENABLED", "true;echo INJECTED"), "input enabled"},
		{"masked yes", w("MASKED", "yes"), "input masked"},
		{"force maybe", w("FORCE", "maybe"), "input force"},
		{"daemonReload 1", w("DAEMONRELOAD", "1"), "input daemonReload"},
		{"daemonReexec on", w("DAEMONREEXEC", "on"), "input daemonReexec"},
		{"noBlock -1", w("NOBLOCK", "-1"), "input noBlock"},
		{"scope unknown", w("SCOPE", "session"), "input scope"},
		{"scope injection", w("SCOPE", "user|echo INJECTED"), "input scope"},
		{"scope dash", w("SCOPE", "--system"), "input scope"},
		{"masked and enabled", w("MASKED", "true"), "masked and enabled"},
		{"masked and started", w("ENABLED", "", "MASKED", "true"), "input state"},
		{"masked and restarted", w("ENABLED", "", "MASKED", "true", "STATE", "restarted"), "input state"},
		{"masked and reloaded", w("ENABLED", "", "MASKED", "true", "STATE", "reloaded"), "input state"},
		{"global with state", w("SCOPE", "global", "DAEMONRELOAD", ""), "input state"},
		{"global with daemonReload", w("SCOPE", "global", "STATE", ""), "daemonReload"},
		{"global with daemonReexec", w("SCOPE", "global", "STATE", "", "DAEMONRELOAD", "", "DAEMONREEXEC", "true"), "daemonReexec"},
	}
	cases = append(cases, negtest.Inject("NAME", base, "input name")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		f := newFake("web", unit{"loaded", "inactive", "dead", "disabled"})
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, &system{run: f.run, isRoot: true})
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
	f.Add("web", "started", "true", "", "false", "system", "false", "false")
	f.Add("web", "", "", "true", "", "global", "", "")
	f.Add("", "", "", "", "true", "user", "true", "true")
	f.Add("ghost", "stopped", "false", "true", "", "system", "", "true")
	f.Add("-x", "paused", "yes", "maybe", "1", "session", "on", "")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "`echo INJECTED`", "x|y", "x&&y", "'", `"`, "\n")
	f.Add("..", "STARTED", "TRUE", "FALSE", "", "GLOBAL", "", "")
	f.Add("web\necho INJECTED", "reloaded", "", "true", "", "", "", "")
	f.Fuzz(func(t *testing.T, name, state, enabled, masked, reload, scope, noBlock, checkOnly string) {
		task.Out = io.Discard
		in := map[string]string{"NAME": name, "STATE": state, "ENABLED": enabled, "MASKED": masked,
			"DAEMONRELOAD": reload, "SCOPE": scope, "NOBLOCK": noBlock, "CHECKONLY": checkOnly}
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
		fk := newFake("web", unit{"loaded", "inactive", "dead", "disabled"})
		r := &task.Run{CheckOnly: co}
		err = run(r, &system{run: fk.run, isRoot: true})
		// The fake's changes never fail, so every error comes before the first change. A daemon reload
		// or reexec runs before the unit is read (so a new unit file is seen) and is not a change.
		var changes []string
		for _, c := range fk.calls {
			if !strings.HasSuffix(c, "daemon-reload") && !strings.HasSuffix(c, "daemon-reexec") {
				changes = append(changes, c)
			}
		}
		if err != nil && len(changes) != 0 {
			t.Fatalf("calls %q after error %v", changes, err)
		}
		if co && len(fk.calls) != 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
	})
}
