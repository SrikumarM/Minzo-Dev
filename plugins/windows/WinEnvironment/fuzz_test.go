// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// FuzzInputs: no panic; a check-only run makes no Set, Delete or broadcast; a real run that worked changes
// nothing the second time.
func FuzzInputs(f *testing.F) {
	for _, s := range [][7]string{
		{"APP_HOME", `C:\app`, "", "", "", "", ""},
		{"Path", "", "user", "", `C:\tools;%SystemRoot%\`, "add", ""},
		{"Path", "", "", "", `c:\A\`, "remove", ""},
		{"APP_HOME", "", "machine", "absent", "", "", ""},
		{"", "", "", "", "", "", "A=1\r\nB=\nPath=%SystemRoot%;C:\\x\nURL=a=b"},
		{"", "", "", "absent", "", "", "APP_HOME\nNOPE"},
		{"A=B", "x\ny", "process", "gone", "; ;", "prepend", "=x\nA=1\na=2"},
		{"x;echo INJECTED", "$(Write-Output INJECTED)", "", "", "x|y", "", "-x=%COMSPEC%"},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6], false)
	}
	f.Fuzz(func(t *testing.T, name, value, scope, state, entries, action, variables string, checkOnly bool) {
		task.Out = io.Discard
		in := map[string]string{"name": name, "value": value, "scope": scope, "state": state, "pathEntries": entries,
			"pathAction": action, "variables": variables}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+task.EnvName(k), v)
		}
		var calls []string
		e := recEnv{fakeEnv{"app_home": {`C:\Old`, false}, "path": {`%SystemRoot%;C:\a`, true}}, &calls}
		try := func(checkOnly bool) (*task.Run, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, func(string, bool) (envStore, error) { return e, nil }, func() error { calls = append(calls, "broadcast"); return nil })
			return r, err
		}
		_, err := try(checkOnly)
		if checkOnly && len(calls) > 0 {
			t.Fatalf("a check-only run made the calls %q", calls)
		}
		if err == nil && !checkOnly {
			calls = nil
			if r, err := try(false); err != nil || r.Changed || len(calls) > 0 {
				t.Fatalf("second run: changed %v, calls %q, err %v", r.Changed, calls, err)
			}
		}
	})
}
