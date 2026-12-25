// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fakeDrives: C: is a local disk, Y: maps to \\srv\old as CONTOSO\old.
type fakeDrives struct {
	maps     map[string]mapping
	calls    []string
	fail     error
	failPath string // Add fails for this path only
}

func newFake() *fakeDrives {
	return &fakeDrives{maps: map[string]mapping{"Y:": {`\\srv\old`, `CONTOSO\old`, true}, "R:": {`\\srv\rem`, `CONTOSO\rem`, false}}}
}

func (f *fakeDrives) Get(l string) (mapping, bool, error) { m, ok := f.maps[l]; return m, ok, nil }
func (f *fakeDrives) Local(l string) (bool, error)        { return l == "C:", nil }
func (f *fakeDrives) Add(l, p, u, pw string) error {
	f.calls = append(f.calls, "add "+l+" "+p+" "+u+" "+pw)
	if f.fail != nil {
		return f.fail
	}
	if p == f.failPath {
		return errors.New("map " + l + " to " + p + ": The specified network password is not correct.")
	}
	f.maps[l] = mapping{p, u, true}
	return nil
}
func (f *fakeDrives) Remove(l string) error {
	f.calls = append(f.calls, "remove "+l)
	if f.fail != nil {
		return f.fail
	}
	delete(f.maps, l)
	return nil
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
}

func TestRun(t *testing.T) {
	tests := []struct {
		name      string
		inputs    map[string]string
		checkOnly bool
		calls     string
	}{
		{"map", map[string]string{"letter": "z", "path": `\\srv\builds\`}, false, `add Z: \\srv\builds  `},
		{"map with credentials", map[string]string{"letter": "Z:", "path": `\\srv\builds`, "username": `CONTOSO\mz`, "password": " s3cret "}, false, `add Z: \\srv\builds CONTOSO\mz  s3cret `},
		{"same path any case", map[string]string{"letter": "Y", "path": `\\SRV\Old`}, false, ""},
		{"same path and user", map[string]string{"letter": "Y", "path": `\\srv\old`, "username": `contoso\OLD`, "password": "x"}, false, ""},
		{"other path", map[string]string{"letter": "Y", "path": `\\srv\new`}, false, `remove Y:|add Y: \\srv\new  `},
		{"other user", map[string]string{"letter": "Y", "path": `\\srv\old`, "username": `CONTOSO\new`}, false, `remove Y:|add Y: \\srv\old CONTOSO\new `},
		{"reconnect a remembered one", map[string]string{"letter": "R", "path": `\\srv\rem`}, false, `remove R:|add R: \\srv\rem CONTOSO\rem `},
		{"remove", map[string]string{"letter": "Y", "state": "absent"}, false, "remove Y:"},
		{"remove when the path matches", map[string]string{"letter": "Y", "state": "absent", "path": `\\srv\OLD`}, false, "remove Y:"},
		{"remove a missing one", map[string]string{"letter": "X", "state": "absent"}, false, ""},
		{"checkOnly", map[string]string{"letter": "Z", "path": `\\srv\builds`}, true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.inputs)
			f := newFake()
			var out bytes.Buffer
			task.Out = &out
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, func() (drives, error) { return f, nil }); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != (tt.calls != "" || tt.checkOnly) {
				t.Errorf("calls %q changed %v, want %q", got, r.Changed, tt.calls)
			}
			if tt.checkOnly && !strings.Contains(out.String(), `Would map Z: to \\srv\builds`) {
				t.Errorf("checkOnly log lacks the Would line:\n%s", out.String())
			}
			if pw := tt.inputs["password"]; pw != "" {
				if !strings.HasPrefix(out.String(), "##mz[task.setsecret]"+pw+"\n") || strings.Count(out.String(), pw) != 1 {
					t.Errorf("the password is not masked first, or shows elsewhere:\n%s", out.String())
				}
			}
			f.calls = nil
			again := &task.Run{}
			if err := run(again, func() (drives, error) { return f, nil }); !tt.checkOnly && (err != nil || again.Changed) {
				t.Errorf("second run changed %v calls %v err %v", again.Changed, f.calls, err)
			}
		})
	}
}

func TestChangeFails(t *testing.T) {
	setInputs(t, map[string]string{"letter": "Z", "path": `\\srv\builds`, "password": "pw-secret"})
	f := newFake()
	f.fail = errors.New("map Z: to \\\\srv\\builds: The specified network password is not correct.")
	var out bytes.Buffer
	task.Out = &out
	r := &task.Run{}
	err := run(r, func() (drives, error) { return f, nil })
	if err == nil || !r.Changed || strings.Contains(err.Error(), "pw-secret") {
		t.Errorf("err %v changed %v", err, r.Changed)
	}
}

// TestRemapFailsRestores: when the new mapping fails after the old one is removed, the old one is mapped back.
func TestRemapFailsRestores(t *testing.T) {
	setInputs(t, map[string]string{"letter": "Y", "path": `\\srv\new`, "username": `CONTOSO\new`, "password": "pw-secret"})
	f := newFake()
	f.failPath = `\\srv\new`
	task.Out = &bytes.Buffer{}
	r := &task.Run{}
	err := run(r, func() (drives, error) { return f, nil })
	if err == nil || !strings.Contains(err.Error(), `the old mapping to \\srv\old is restored`) || strings.Contains(err.Error(), "pw-secret") || !r.Changed {
		t.Errorf("err %v changed %v", err, r.Changed)
	}
	if got := strings.Join(f.calls, "|"); got != `remove Y:|add Y: \\srv\new CONTOSO\new pw-secret|add Y: \\srv\old CONTOSO\old ` {
		t.Errorf("calls %q", got)
	}
	if m := f.maps["Y:"]; m.Path != `\\srv\old` || m.User != `CONTOSO\old` {
		t.Errorf("Y: is %+v, want the old mapping back", m)
	}
}
