// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

type fakeVar struct {
	value  string
	expand bool
}

// fakeEnv matches names without case, as the registry does, and records every Set.
type fakeEnv struct {
	vars map[string]fakeVar
	sets []string
}

func (f *fakeEnv) Get(n string) (string, bool, bool, error) {
	v, ok := f.vars[strings.ToLower(n)]
	return v.value, v.expand, ok, nil
}

func (f *fakeEnv) Set(n, v string, x bool) error {
	f.sets = append(f.sets, n)
	f.vars[strings.ToLower(n)] = fakeVar{v, x}
	return nil
}

// inputs returns an input getter over m, trimmed like task.Input.
func inputs(m map[string]string) func(string) string {
	return func(n string) string { return strings.TrimSpace(m[n]) }
}

func TestMerge(t *testing.T) {
	for _, tt := range []struct {
		cur, elements string
		remove        bool
		want          string
	}{
		{`C:\a;C:\b`, `c:\B\`, false, `C:\a;C:\b`},
		{`C:\a;C:\b;`, `C:\c;C:\a;C:\d`, false, `C:\a;C:\b;C:\c;C:\d`},
		{``, `C:\c`, false, `C:\c`},
		{`%SystemRoot%\system32;C:\x`, `%SYSTEMROOT%\System32\`, false, `%SystemRoot%\system32;C:\x`},
		{`C:\Windows\system32`, `%SystemRoot%\system32`, false, `C:\Windows\system32;%SystemRoot%\system32`},
		{`C:\;D:`, `c:\\`, false, `C:\;D:`},
		{`C:\;D:`, `C:`, false, `C:\;D:;C:`},
		{`D:\`, `D:`, false, `D:\;D:`},
		{`C:\a;;C:\b;c:\A\`, `C:\A`, true, `;C:\b`},
		{`C:\a;C:\b`, `C:\z`, true, `C:\a;C:\b`},
		{`.;C:\a`, `.`, true, `C:\a`},
	} {
		if got, _ := merge(tt.cur, strings.Split(tt.elements, ";"), tt.remove); got != tt.want {
			t.Errorf("merge(%q, %q, %v) = %q, want %q", tt.cur, tt.elements, tt.remove, got, tt.want)
		}
	}
}

func TestCheckElement(t *testing.T) {
	for _, e := range []string{`C:\Tools\bin`, `c:/tools`, `C:\`, `\\server\share`, `\\server\share\bin`, `%SystemRoot%\system32`,
		`%ProgramFiles(x86)%\Git\cmd`, `%X%`, `C:\Program Files\Foo, Inc\bin`, `C:\x;echo`, `C:\$(echo INJECTED)`, "C:\\a`b", `C:\a&b`} {
		if err := checkElement(e); err != nil {
			t.Errorf("checkElement(%q): %v", e, err)
		}
	}
	for _, e := range []string{`bin`, `.`, `..`, `.\bin`, `\Windows`, `C:relative`, `C:`, `C:\a\..\b`, `C:\.\b`, `\\server`,
		`\\.\PhysicalDrive0`, `\\?\C:\x`, `%%\x`, `%unclosed\x`, `C:\a"b`, `C:\a|b`, `C:\a<b`, `C:\a?`, `C:\a*`, `C:\x:stream`, `-x`, `/x`,
		`echo INJECTED`, `$(echo INJECTED)`} {
		if err := checkElement(e); err == nil || !strings.Contains(err.Error(), "the input elements") {
			t.Errorf("checkElement(%q) = %v, want an error naming elements", e, err)
		}
	}
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	start := func() map[string]fakeVar {
		return map[string]fakeVar{
			"path":    {`%SystemRoot%\system32;C:\jdk\bin`, true},
			"mz_flat": {`C:\a`, false},
			"mz_lit":  {`C:\a;%X%\b`, false},
		}
	}
	tests := []struct {
		name      string
		in        map[string]string
		checkOnly bool
		want      map[string]fakeVar // the variables that differ after the run
	}{
		{"add to PATH by default", map[string]string{"elements": "C:\\tools\n%SystemRoot%\\System32\\ ; C:\\bin"}, false,
			map[string]fakeVar{"path": {`%SystemRoot%\system32;C:\jdk\bin;C:\tools;C:\bin`, true}}},
		{"already there", map[string]string{"elements": `c:\JDK\bin\`}, false, nil},
		{"remove keeps expand", map[string]string{"elements": `%systemroot%\system32`, "state": "absent"}, false,
			map[string]fakeVar{"path": {`C:\jdk\bin`, true}}},
		{"remove the last one keeps an empty variable", map[string]string{"name": "MZ_FLAT", "elements": `C:\a\`, "state": "Absent"}, false,
			map[string]fakeVar{"mz_flat": {"", false}}},
		{"remove from an unset variable", map[string]string{"name": "MZ_NONE", "elements": `C:\x`, "state": "absent"}, false, nil},
		{"remove what is not there", map[string]string{"elements": `C:\nope`, "state": "absent"}, false, nil},
		{"create a new variable", map[string]string{"name": "MZ_TEST_PATH", "elements": `C:\x`, "scope": "user"}, false,
			map[string]fakeVar{"mz_test_path": {`C:\x`, false}}},
		{"a new one with a reference is expandable", map[string]string{"name": "MZ_TEST_PATH", "elements": `%TEMP%\mz`, "scope": "User"}, false,
			map[string]fakeVar{"mz_test_path": {`%TEMP%\mz`, true}}},
		{"a reference makes a plain one expandable", map[string]string{"name": "mz_flat", "elements": `%TEMP%\mz`}, false,
			map[string]fakeVar{"mz_flat": {`C:\a;%TEMP%\mz`, true}}},
		{"removing keeps a plain string with a reference plain", map[string]string{"name": "MZ_LIT", "elements": `C:\a`, "state": "absent"}, false,
			map[string]fakeVar{"mz_lit": {`%X%\b`, false}}},
		{"adding a plain entry keeps it plain", map[string]string{"name": "MZ_LIT", "elements": `C:\c`}, false,
			map[string]fakeVar{"mz_lit": {`C:\a;%X%\b;C:\c`, false}}},
		{"checkOnly", map[string]string{"elements": `C:\new`}, true, nil},
		{"checkOnly remove", map[string]string{"elements": `C:\jdk\bin`, "state": "absent"}, true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeEnv{vars: start()}
			wantScope := strings.ToLower(tt.in["scope"])
			if wantScope == "" {
				wantScope = "machine"
			}
			sent := 0
			open := func(scope string, readOnly bool) (envStore, error) {
				if scope != wantScope || readOnly != tt.checkOnly {
					t.Errorf("open %s readOnly %v", scope, readOnly)
				}
				return f, nil
			}
			bc := func() error { sent++; return nil }
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, inputs(tt.in), open, bc); err != nil {
				t.Fatal(err)
			}
			want := start()
			for k, v := range tt.want {
				want[k] = v
			}
			wantChanged := tt.want != nil || tt.checkOnly
			if r.Changed != wantChanged || len(f.vars) != len(want) {
				t.Errorf("changed %v vars %v, want %v %v", r.Changed, f.vars, wantChanged, want)
			}
			for k, v := range want {
				if f.vars[k] != v {
					t.Errorf("%s = %+v, want %+v", k, f.vars[k], v)
				}
			}
			if tt.checkOnly && len(f.sets) > 0 {
				t.Errorf("checkOnly set %v", f.sets)
			}
			if wantSent := map[bool]int{true: 1}[r.Changed && !tt.checkOnly]; sent != wantSent {
				t.Errorf("broadcast %d times, want %d", sent, wantSent)
			}
			again := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(again, inputs(tt.in), open, bc); err != nil || (!tt.checkOnly && again.Changed) {
				t.Errorf("second run changed %v err %v", again.Changed, err)
			}
		})
	}
}

func TestRunStoreErrors(t *testing.T) {
	task.Out = io.Discard
	in := inputs(map[string]string{"elements": `C:\x`})
	boom := errBoom
	if err := run(&task.Run{}, in, func(string, bool) (envStore, error) { return nil, boom }, nil); !errors.Is(err, boom) {
		t.Errorf("open error: %v", err)
	}
	if err := run(&task.Run{}, in, func(string, bool) (envStore, error) { return errStore{}, nil }, nil); !errors.Is(err, boom) {
		t.Errorf("get error: %v", err)
	}
	f := &fakeEnv{vars: map[string]fakeVar{"path": {strings.Repeat("x", maxValue-2), false}}}
	r := &task.Run{}
	if err := run(r, in, func(string, bool) (envStore, error) { return f, nil }, nil); err == nil || r.Changed || len(f.sets) > 0 {
		t.Errorf("too long: err %v changed %v sets %v", err, r.Changed, f.sets)
	}
	// A failed broadcast is a warning: the change is stored and the run succeeds.
	f = &fakeEnv{vars: map[string]fakeVar{}}
	r = &task.Run{}
	if err := run(r, in, func(string, bool) (envStore, error) { return f, nil }, func() error { return boom }); err != nil || !r.Changed {
		t.Errorf("broadcast error: err %v changed %v", err, r.Changed)
	}
}

var errBoom = errors.New("boom")

type errStore struct{}

func (errStore) Get(string) (string, bool, bool, error) { return "", false, false, errBoom }
func (errStore) Set(string, string, bool) error         { return nil }
