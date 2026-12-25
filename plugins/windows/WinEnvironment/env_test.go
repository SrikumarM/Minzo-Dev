// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

type fakeVar struct {
	value  string
	expand bool
}

// fakeEnv matches names without case, as the registry does.
type fakeEnv map[string]fakeVar

func (f fakeEnv) Get(n string) (string, bool, bool, error) {
	v, ok := f[strings.ToLower(n)]
	return v.value, v.expand, ok, nil
}
func (f fakeEnv) Set(n, v string, x bool) error { f[strings.ToLower(n)] = fakeVar{v, x}; return nil }
func (f fakeEnv) Delete(n string) error         { delete(f, strings.ToLower(n)); return nil }

func TestEditPath(t *testing.T) {
	for _, tt := range []struct {
		cur, entries string
		remove       bool
		want         string
	}{
		{`C:\a;C:\b`, `c:\B\`, false, `C:\a;C:\b`},
		{`C:\a;C:\b;`, `C:\c;C:\a;C:\c`, false, `C:\a;C:\b;C:\c`},
		{``, `C:\c`, false, `C:\c`},
		{`C:\a;;C:\b`, `C:\A`, true, `;C:\b`},
		{`C:\a;C:\b`, `C:\z`, true, `C:\a;C:\b`},
	} {
		if got, _ := editPath(tt.cur, strings.Split(tt.entries, ";"), tt.remove); got != tt.want {
			t.Errorf("editPath(%q, %q, %v) = %q, want %q", tt.cur, tt.entries, tt.remove, got, tt.want)
		}
	}
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	start := func() fakeEnv {
		return fakeEnv{"java_home": {`C:\jdk`, false}, "path": {`%SystemRoot%;C:\jdk\bin`, true}}
	}
	tests := []struct {
		name      string
		inputs    map[string]string
		checkOnly bool
		want      fakeEnv // what differs after the run; the value "gone" marks a deleted variable
		changed   bool
	}{
		{"set a new variable", map[string]string{"NAME": "APP_HOME", "VALUE": `C:\app`}, false,
			fakeEnv{"app_home": {`C:\app`, false}}, true},
		{"same value", map[string]string{"NAME": "java_home", "VALUE": `C:\jdk`}, false, nil, false},
		{"a reference makes it expandable", map[string]string{"NAME": "JAVA_HOME", "VALUE": `%ProgramFiles%\jdk`}, false,
			fakeEnv{"java_home": {`%ProgramFiles%\jdk`, true}}, true},
		{"add path entries", map[string]string{"NAME": "Path", "PATHENTRIES": "C:\\tools\n%SystemRoot%\\ ; C:\\bin"}, false,
			fakeEnv{"path": {`%SystemRoot%;C:\jdk\bin;C:\tools;C:\bin`, true}}, true},
		{"entries already there", map[string]string{"NAME": "PATH", "PATHENTRIES": `c:\JDK\bin\`}, false, nil, false},
		{"remove a path entry keeps expand", map[string]string{"NAME": "Path", "PATHENTRIES": `%systemroot%`, "PATHACTION": "remove"}, false,
			fakeEnv{"path": {`C:\jdk\bin`, true}}, true},
		{"delete", map[string]string{"NAME": "JAVA_HOME", "STATE": "absent"}, false, fakeEnv{"java_home": {value: "gone"}}, true},
		{"remove from an absent one", map[string]string{"NAME": "NOPE", "PATHENTRIES": `C:\x`, "PATHACTION": "remove"}, false, nil, false},
		{"add nothing new keeps the type", map[string]string{"NAME": "JAVA_HOME", "PATHENTRIES": `C:\jdk`}, false, nil, false},
		{"delete an absent one", map[string]string{"NAME": "NOPE", "STATE": "absent"}, false, nil, false},
		{"user scope", map[string]string{"NAME": "X", "VALUE": "1", "SCOPE": "user"}, false, fakeEnv{"x": {"1", false}}, true},
		{"checkOnly", map[string]string{"NAME": "Path", "PATHENTRIES": `C:\new`}, true, nil, true},
		{"variables set and delete", map[string]string{"VARIABLES": "APP_HOME=C:\\app\r\n\n JAVA_HOME= \nNOPE=\nURL=a=b"}, false,
			fakeEnv{"app_home": {`C:\app`, false}, "java_home": {value: "gone"}, "url": {"a=b", false}}, true},
		{"variables already so", map[string]string{"VARIABLES": "java_home=C:\\jdk\nNOPE="}, false, nil, false},
		{"variables absent", map[string]string{"VARIABLES": "JAVA_HOME\nNOPE\n", "STATE": "absent"}, false, fakeEnv{"java_home": {value: "gone"}}, true},
		{"variables keep expand", map[string]string{"VARIABLES": "Path=%SystemRoot%", "SCOPE": "user"}, false, fakeEnv{"path": {"%SystemRoot%", true}}, true},
		{"variables checkOnly", map[string]string{"VARIABLES": "A=1\nB=2"}, true, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := start()
			wantScope := "machine"
			if tt.inputs["SCOPE"] != "" {
				wantScope = tt.inputs["SCOPE"]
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
			if err := run(r, open, bc); err != nil {
				t.Fatal(err)
			}
			want := start()
			for k, v := range tt.want {
				want[k] = v
				if v.value == "gone" {
					delete(want, k)
				}
			}
			if r.Changed != tt.changed || len(f) != len(want) {
				t.Errorf("changed %v vars %v, want %v %v", r.Changed, f, tt.changed, want)
			}
			for k, v := range want {
				if f[k] != v {
					t.Errorf("%s = %+v, want %+v", k, f[k], v)
				}
			}
			if wantSent := map[bool]int{true: 1}[r.Changed && !tt.checkOnly]; sent != wantSent {
				t.Errorf("broadcast %d times, want %d", sent, wantSent)
			}
			again := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(again, open, bc); err != nil || (!tt.checkOnly && again.Changed) {
				t.Errorf("second run changed %v err %v", again.Changed, err)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	for want, inputs := range map[string]map[string]string{
		"name is required":  {"VALUE": "x"},
		"holds =":           {"NAME": "A=B", "VALUE": "x"},
		"not both":          {"NAME": "A", "VALUE": "x", "PATHENTRIES": "y"},
		"pathAction remove": {"NAME": "A", "STATE": "absent", "PATHENTRIES": "y"},
		"give value":        {"NAME": "A"},
		"not one of":        {"NAME": "A", "VALUE": "x", "SCOPE": "global"},
	} {
		t.Run(want, func(t *testing.T) {
			for k, v := range inputs {
				t.Setenv("INPUT_"+k, v)
			}
			err := run(&task.Run{}, func(string, bool) (envStore, error) { t.Fatal("opened"); return nil, nil }, func() error { return nil })
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err %v, want %q", err, want)
			}
		})
	}
}
