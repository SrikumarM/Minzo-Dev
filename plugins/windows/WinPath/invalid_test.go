// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: opening the scope and Get are the reads allowed; Set and the broadcast are changes.
func TestInvalidInputs(t *testing.T) {
	cases := []checktest.Case{
		{"elements missing", map[string]string{"name": "MZ_TEST_PATH"}, "elements is required"},
		{"elements empty", map[string]string{"elements": ""}, "elements is required"},
		{"elements spaces", map[string]string{"elements": "   "}, "elements is required"},
		{"elements newline only", map[string]string{"elements": "\n"}, "elements is required"},
		{"elements only separators", map[string]string{"elements": "; ;\n ;"}, "elements is required"},
		{"element relative", map[string]string{"elements": `bin`}, "the input elements"},
		{"element dot", map[string]string{"elements": `.`}, "the input elements"},
		{"element root of the drive", map[string]string{"elements": `\Windows`}, "the input elements"},
		{"element drive relative", map[string]string{"elements": `C:tools`}, "the input elements"},
		{"element dot dot", map[string]string{"elements": `C:\a\..\Windows`}, "the input elements"},
		{"element device path", map[string]string{"elements": `\\?\C:\x`}, "the input elements"},
		{"element dash", map[string]string{"elements": `-x`}, "the input elements"},
		{"element slash", map[string]string{"elements": `/x`}, "the input elements"},
		{"element tab", map[string]string{"elements": "C:\\a\tb"}, "the input elements"},
		{"one bad among good", map[string]string{"elements": "C:\\ok\nrelative"}, "the input elements"},
		{"semicolon splits off an injection", map[string]string{"elements": `C:\a;echo INJECTED`}, "the input elements"},
		{"command substitution", map[string]string{"elements": `$(echo INJECTED)`}, "the input elements"},
		{"backtick", map[string]string{"elements": "`calc`"}, "the input elements"},
		{"quote", map[string]string{"elements": `C:\a"b`}, "the input elements"},
		{"pipe", map[string]string{"elements": `C:\a|calc`}, "the input elements"},
		{"ampersand", map[string]string{"elements": `&calc`}, "the input elements"},
		{"name with =", map[string]string{"name": "A=B", "elements": `C:\x`}, "the input name"},
		{"name with a new line", map[string]string{"name": "MZ\nPath", "elements": `C:\x`}, "the input name"},
		{"state unknown", map[string]string{"elements": `C:\x`, "state": "gone"}, "the input state"},
		{"state bool", map[string]string{"elements": `C:\x`, "state": "yes"}, "the input state"},
		{"scope unknown", map[string]string{"elements": `C:\x`, "scope": "process"}, "the input scope"},
		{"scope injection", map[string]string{"elements": `C:\x`, "scope": "user;echo INJECTED"}, "the input scope"},
		{"absent with a control character", map[string]string{"elements": "C:\\a\x7f", "state": "absent"}, "the input elements"},
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fakeEnv{vars: map[string]fakeVar{"path": {`C:\a`, true}}}
		var calls []string
		err := run(r, task.Input, func(string, bool) (envStore, error) { return f, nil }, func() error { calls = append(calls, "broadcast"); return nil })
		return append(calls, f.sets...), err
	})
}

// TestNUL: the environment cannot carry a NUL byte on every OS, so these go through a getter.
func TestNUL(t *testing.T) {
	for _, in := range []map[string]string{{"elements": "C:\\a\x00b"}, {"elements": `C:\a`, "name": "MZ\x00X"}} {
		f := &fakeEnv{vars: map[string]fakeVar{}}
		r := &task.Run{}
		err := run(r, inputs(in), func(string, bool) (envStore, error) { return f, nil }, func() error { return nil })
		if err == nil || !strings.Contains(err.Error(), "the input") || r.Changed || len(f.sets) > 0 {
			t.Errorf("%q: err %v changed %v sets %v", in, err, r.Changed, f.sets)
		}
	}
}
