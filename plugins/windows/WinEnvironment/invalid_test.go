// SPDX-License-Identifier: Apache-2.0

package main

import (
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// recEnv records the changing calls of a fakeEnv.
type recEnv struct {
	fakeEnv
	calls *[]string
}

func (e recEnv) Set(n, v string, x bool) error {
	*e.calls = append(*e.calls, "set "+n)
	return e.fakeEnv.Set(n, v, x)
}
func (e recEnv) Delete(n string) error {
	*e.calls = append(*e.calls, "delete "+n)
	return e.fakeEnv.Delete(n)
}

// TestInvalidInputs: opening the scope and Get are the reads allowed; Set, Delete and the broadcast are changes.
func TestInvalidInputs(t *testing.T) {
	cases := []checktest.Case{
		{"name missing", map[string]string{"value": "x"}, "name is required"},
		{"name empty", map[string]string{"name": "", "value": "x"}, "name is required"},
		{"name spaces", map[string]string{"name": "   ", "value": "x"}, "name is required"},
		{"name newline only", map[string]string{"name": "\n", "value": "x"}, "name is required"},
		{"name with =", map[string]string{"name": "A=B", "value": "x"}, "holds ="},
		{"name with a new line", map[string]string{"name": "A\nPath", "value": "x"}, "the input name"},
		{"value with a new line", map[string]string{"name": "APP_HOME", "value": `C:\App` + "\n" + `D:\Evil`}, "the input value"},
		{"value missing", map[string]string{"name": "APP_HOME"}, "give value"},
		{"value spaces", map[string]string{"name": "APP_HOME", "value": "   "}, "give value"},
		{"pathEntries only separators", map[string]string{"name": "Path", "pathEntries": "; ;\n ;"}, "give value"},
		{"value and pathEntries", map[string]string{"name": "Path", "value": `C:\x`, "pathEntries": `C:\y`}, "value or pathEntries"},
		{"absent with pathEntries", map[string]string{"name": "Path", "state": "absent", "pathEntries": `C:\y`}, "state absent deletes"},
		{"absent with value", map[string]string{"name": "APP_HOME", "state": "absent", "value": `C:\App`}, "the input value"},
		{"scope unknown", map[string]string{"name": "APP_HOME", "value": "x", "scope": "process"}, "the input scope"},
		{"state unknown", map[string]string{"name": "APP_HOME", "value": "x", "state": "unset"}, "the input state"},
		{"pathAction unknown", map[string]string{"name": "Path", "pathEntries": `C:\y`, "pathAction": "prepend"}, "the input pathAction"},
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		var calls []string
		e := recEnv{fakeEnv{"app_home": {`C:\Old`, false}, "path": {`C:\a`, true}}, &calls}
		err := run(r, func(string, bool) (envStore, error) { return e, nil }, func() error { calls = append(calls, "broadcast"); return nil })
		return calls, err
	})
}
