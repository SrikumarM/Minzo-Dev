// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fakeProfiles: users alice (profile C:\Users\alice), bob (none), agent (C:\Users\agent, the agent's own),
// logged (C:\Users\logged, loaded) and the group devs. S-gone has a profile at C:\Users\old, and so has
// S-gone2; S-1-5-18 has C:\Windows\system32\config\systemprofile.
type fakeProfiles struct {
	list   []profile
	loaded []string
	calls  []string
	fail   error
}

func newFake() *fakeProfiles {
	return &fakeProfiles{
		list: []profile{{"S-alice", `C:\Users\alice`}, {"S-agent", `C:\Users\agent`}, {"S-logged", `C:\Users\logged`},
			{"S-gone", `C:\Users\old`}, {"S-gone2", `C:\Users\OLD\`}, {"S-1-5-18", `C:\Windows\system32\config\systemprofile`}},
		loaded: []string{"S-logged", "S-agent", "S-1-5-18"},
	}
}

func (f *fakeProfiles) Resolve(u string) (account, error) {
	if strings.HasPrefix(u, "S-") {
		known := slices.Contains([]string{"S-alice", "S-bob"}, u)
		return account{u, "PC\\" + strings.TrimPrefix(u, "S-"), known, known}, nil
	}
	if i := strings.LastIndex(u, `\`); i >= 0 {
		u = u[i+1:]
	}
	u = strings.ToLower(u)
	switch u {
	case "alice", "bob", "agent", "logged":
		return account{"S-" + u, `PC\` + u, true, true}, nil
	case "devs":
		return account{"S-devs", `PC\devs`, true, false}, nil
	case "system":
		return account{"S-1-5-18", `NT AUTHORITY\SYSTEM`, true, true}, nil
	}
	return account{}, errors.New("the account " + u + " is not found")
}
func (f *fakeProfiles) List() ([]profile, error)        { return slices.Clone(f.list), nil }
func (f *fakeProfiles) Dir() (string, error)            { return `C:\Users`, nil }
func (f *fakeProfiles) Loaded(sid string) (bool, error) { return slices.Contains(f.loaded, sid), nil }
func (f *fakeProfiles) Self() (string, error)           { return "S-agent", nil }
func (f *fakeProfiles) Create(sid, name string) (string, error) {
	f.calls = append(f.calls, "create "+sid+" "+name)
	if f.fail != nil {
		return "", f.fail
	}
	p := `C:\Users\` + name
	f.list = append(f.list, profile{sid, p})
	return p, nil
}
func (f *fakeProfiles) Delete(sid string) error {
	f.calls = append(f.calls, "delete "+sid)
	if f.fail != nil {
		return f.fail
	}
	f.list = slices.DeleteFunc(f.list, func(p profile) bool { return p.SID == sid })
	return nil
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
}

// output reads the value of an output variable from the logging commands.
func output(log, name string) string {
	for _, l := range strings.Split(log, "\n") {
		if v, ok := strings.CutPrefix(l, "##mz[task.setvariable variable="+name+";isOutput=true]"); ok {
			return v
		}
	}
	return "unset"
}

func TestRun(t *testing.T) {
	tests := []struct {
		name      string
		inputs    map[string]string
		checkOnly bool
		calls     string
		path      string
	}{
		{"create", map[string]string{"username": `.\Bob`}, false, "create S-bob bob", `C:\Users\bob`},
		{"create in a named folder", map[string]string{"username": "bob", "name": "MinzoTestBob"}, false, "create S-bob MinzoTestBob", `C:\Users\MinzoTestBob`},
		{"create by security id", map[string]string{"username": "S-bob", "state": "present"}, false, "create S-bob bob", `C:\Users\bob`},
		{"exists", map[string]string{"username": "alice", "name": "other"}, false, "", `C:\Users\alice`},
		{"remove by user", map[string]string{"username": "PC\\alice", "state": "absent"}, false, "delete S-alice", `C:\Users\alice`},
		{"remove a missing one", map[string]string{"username": "bob", "state": "absent"}, false, "", ""},
		{"remove by a deleted account's id", map[string]string{"username": "S-gone", "state": "absent"}, false, "delete S-gone", `C:\Users\old`},
		{"remove by name", map[string]string{"name": "alice", "state": "absent"}, false, "delete S-alice", `C:\Users\alice`},
		{"remove several by name", map[string]string{"name": "old", "state": "absent", "removeMultiple": "true"}, false, "delete S-gone|delete S-gone2", `C:\Users\old,C:\Users\OLD\`},
		{"remove by a name nobody uses", map[string]string{"name": "nobody", "state": "absent"}, false, "", ""},
		{"user wins over name", map[string]string{"username": "alice", "name": "old", "state": "absent"}, false, "delete S-alice", `C:\Users\alice`},
		{"checkOnly create", map[string]string{"username": "bob"}, true, "", `C:\Users\bob`},
		{"checkOnly remove", map[string]string{"username": "alice", "state": "absent"}, true, "", `C:\Users\alice`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.inputs)
			f := newFake()
			var out bytes.Buffer
			task.Out = &out
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, func() (profiles, error) { return f, nil }); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != (tt.calls != "" || tt.checkOnly) {
				t.Errorf("calls %q changed %v, want %q", got, r.Changed, tt.calls)
			}
			if got := output(out.String(), "path"); got != tt.path {
				t.Errorf("path %q, want %q", got, tt.path)
			}
			if tt.checkOnly && !strings.Contains(out.String(), "Would ") {
				t.Errorf("checkOnly log lacks a Would line:\n%s", out.String())
			}
			f.calls = nil
			again := &task.Run{}
			if err := run(again, func() (profiles, error) { return f, nil }); !tt.checkOnly && (err != nil || again.Changed) {
				t.Errorf("second run changed %v calls %v err %v", again.Changed, f.calls, err)
			}
		})
	}
}

func TestRefusals(t *testing.T) {
	for want, in := range map[string]map[string]string{
		"the account the agent runs as": {"username": "agent", "state": "absent"},
		"built-in service account":      {"username": "SYSTEM", "state": "absent"},
		"is loaded":                     {"username": "logged", "state": "absent"},
		"removeMultiple to true":        {"name": "old", "state": "absent"},
	} {
		t.Run(want, func(t *testing.T) {
			setInputs(t, in)
			for _, checkOnly := range []bool{false, true} {
				f := newFake()
				task.Out = &bytes.Buffer{}
				r := &task.Run{CheckOnly: checkOnly}
				err := run(r, func() (profiles, error) { return f, nil })
				if err == nil || !strings.Contains(err.Error(), want) || len(f.calls) > 0 || r.Changed {
					t.Errorf("checkOnly %v: err %v calls %v changed %v", checkOnly, err, f.calls, r.Changed)
				}
			}
		})
	}
	t.Run("one refused profile stops them all", func(t *testing.T) {
		setInputs(t, map[string]string{"name": "old", "state": "absent", "removeMultiple": "true"})
		f := newFake()
		f.loaded = append(f.loaded, "S-gone2")
		task.Out = &bytes.Buffer{}
		r := &task.Run{}
		if err := run(r, func() (profiles, error) { return f, nil }); err == nil || len(f.calls) > 0 {
			t.Errorf("err %v calls %v", err, f.calls)
		}
	})
}

func TestChangeFails(t *testing.T) {
	setInputs(t, map[string]string{"username": "bob"})
	f := newFake()
	f.fail = errors.New("create the profile of S-bob: access is denied (this needs an agent running as administrator)")
	task.Out = &bytes.Buffer{}
	r := &task.Run{}
	if err := run(r, func() (profiles, error) { return f, nil }); err == nil || !strings.Contains(err.Error(), "needs an agent running as administrator") || !r.Changed {
		t.Errorf("err %v changed %v", err, r.Changed)
	}
}
