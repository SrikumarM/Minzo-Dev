// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before systemctl runs anything but show; the fake records every other call.
func TestInvalid(t *testing.T) {
	base := map[string]string{"NAME": "web", "STATE": "started", "ENABLED": "true", "DAEMONRELOAD": "true"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "name is required"},
		{"name spaces", w("NAME", "   "), "name is required"},
		{"name only a newline", w("NAME", "\n"), "name is required"},
		{"name with a space", w("NAME", "my unit"), "not valid"},
		{"name with a slash", w("NAME", "/etc/passwd"), "not valid"},
		{"name too long", w("NAME", strings.Repeat("a", 256)), "not valid"},
		{"state unknown", w("STATE", "paused"), "input state"},
		{"state injection", w("STATE", "started;echo INJECTED"), "input state"},
		{"enabled yes", w("ENABLED", "yes"), "input enabled"},
		{"enabled 1", w("ENABLED", "1"), "input enabled"},
		{"enabled maybe", w("ENABLED", "maybe"), "input enabled"},
		{"daemonReload 1", w("DAEMONRELOAD", "1"), "input daemonReload"},
		{"sleep a word", w("SLEEP", "abc"), "input sleep"},
		{"sleep negative", w("SLEEP", "-1"), "input sleep"},
		{"sleep too long", w("SLEEP", "86401"), "input sleep"},
		{"sleep huge", w("SLEEP", strings.Repeat("9", 25)), "input sleep"},
		{"sleep injection", w("SLEEP", "1;echo INJECTED"), "input sleep"},
		{"pattern two lines", w("PATTERN", "webd\necho INJECTED"), "input pattern"},
		{"pattern with a CR", w("PATTERN", "webd\recho INJECTED"), "input pattern"},
	}
	cases = append(cases, negtest.Inject("NAME", base, "not valid")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		f := &fake{load: "loaded", active: "inactive", file: "disabled"}
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, f.run)
			return r.Changed, f.calls, err
		}
	})
}
