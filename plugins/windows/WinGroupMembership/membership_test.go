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

// fakeGroups has the groups MzGroup (alice, bob) and Administrators (agent, bob). Resolve knows alice,
// bob, carol and agent, by any case and with .\ or PC\ in front, and their security ids S-alice and so on.
type fakeGroups struct {
	members map[string][]string // group to SIDs
	calls   []string
	fail    error
}

func newFake() *fakeGroups {
	return &fakeGroups{members: map[string][]string{"MzGroup": {"S-alice", "S-bob"}, "Administrators": {"S-agent", "S-bob"}}}
}

func (f *fakeGroups) Get(n string) (string, bool, error) {
	if _, ok := f.members[n]; !ok {
		return "", false, nil
	}
	if n == "Administrators" {
		return sidAdministrators, true, nil
	}
	return "S-" + n, true, nil
}
func (f *fakeGroups) Members(n string) ([]member, error) {
	var out []member
	for _, s := range f.members[n] {
		out = append(out, member{s, `PC\` + strings.TrimPrefix(s, "S-")})
	}
	return out, nil
}
func (f *fakeGroups) Resolve(a string) (member, error) {
	if i := strings.LastIndex(a, `\`); i >= 0 {
		a = a[i+1:]
	}
	a = strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(a, "S-"), "s-"))
	if !slices.Contains([]string{"alice", "bob", "carol", "agent", "dadmins"}, a) {
		return member{}, errors.New("the account " + a + " is not found")
	}
	return member{"S-" + a, `PC\` + a}, nil
}

// Self: the agent is in the group dadmins (as in CONTOSO\Domain Admins) by its token.
func (f *fakeGroups) Self() (string, []string, error) { return "S-agent", []string{"S-dadmins"}, nil }

func (f *fakeGroups) AddMember(g, s string) error {
	f.calls = append(f.calls, "add "+s)
	if f.fail != nil {
		return f.fail
	}
	f.members[g] = append(f.members[g], s)
	return nil
}
func (f *fakeGroups) RemoveMember(g, s string) error {
	f.calls = append(f.calls, "remove "+s)
	if f.fail != nil {
		return f.fail
	}
	f.members[g] = slices.DeleteFunc(f.members[g], func(x string) bool { return x == s })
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
		outputs   string // the added, removed and members outputs, joined by |
	}{
		{"present adds the missing one", map[string]string{"name": "MzGroup", "members": "alice, .\\Carol"}, false, "add S-carol", `PC\carol||PC\alice,PC\bob,PC\carol`},
		{"present already in", map[string]string{"name": "MzGroup", "members": "PC\\ALICE\nbob"}, false, "", `||PC\alice,PC\bob`},
		{"same member twice", map[string]string{"name": "MzGroup", "members": "carol,carol"}, false, "add S-carol", `PC\carol||PC\alice,PC\bob,PC\carol`},
		{"absent removes", map[string]string{"name": "MzGroup", "members": "bob,carol", "state": "absent"}, false, "remove S-bob", `|PC\bob|PC\alice`},
		{"absent not a member", map[string]string{"name": "MzGroup", "members": "carol", "state": "absent"}, false, "", `||PC\alice,PC\bob`},
		{"pure", map[string]string{"name": "MzGroup", "members": "carol,alice", "state": "Pure"}, false, "add S-carol|remove S-bob", `PC\carol|PC\bob|PC\alice,PC\carol`},
		{"pure already", map[string]string{"name": "MzGroup", "members": "bob,alice", "state": "pure"}, false, "", `||PC\alice,PC\bob`},
		{"pure keeps the agent when listed", map[string]string{"name": "Administrators", "members": "agent", "state": "pure"}, false, "remove S-bob", `|PC\bob|PC\agent`},
		{"absent from Administrators leaving one", map[string]string{"name": "Administrators", "members": "bob", "state": "absent"}, false, "remove S-bob", `|PC\bob|PC\agent`},
		{"checkOnly", map[string]string{"name": "MzGroup", "members": "carol", "state": "pure"}, true, "", `PC\carol|PC\alice,PC\bob|PC\carol`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.inputs)
			f := newFake()
			var out bytes.Buffer
			task.Out = &out
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, func() (groups, error) { return f, nil }); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != (tt.calls != "" || tt.checkOnly) {
				t.Errorf("calls %q changed %v, want %q", got, r.Changed, tt.calls)
			}
			var got []string
			for _, o := range []string{"added", "removed", "members"} {
				got = append(got, output(out.String(), o))
			}
			if g := strings.Join(got, "|"); g != tt.outputs {
				t.Errorf("outputs %q, want %q", g, tt.outputs)
			}
			if tt.checkOnly && !strings.Contains(out.String(), "Would add PC\\carol to MzGroup") {
				t.Errorf("checkOnly log lacks the Would line:\n%s", out.String())
			}
			f.calls = nil
			again := &task.Run{}
			if err := run(again, func() (groups, error) { return f, nil }); !tt.checkOnly && (err != nil || again.Changed) {
				t.Errorf("second run changed %v calls %v err %v", again.Changed, f.calls, err)
			}
		})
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

func TestRefusals(t *testing.T) {
	for name, in := range map[string]map[string]string{
		"pure drops the agent":           {"name": "Administrators", "members": "bob", "state": "pure"},
		"absent removes the agent":       {"name": "Administrators", "members": "agent", "state": "absent"},
		"pure drops the agent elsewhere": {"name": "MzGroup", "members": "carol", "state": "pure"},
	} {
		t.Run(name, func(t *testing.T) {
			setInputs(t, in)
			f := newFake()
			f.members["MzGroup"] = []string{"S-agent"}
			for _, checkOnly := range []bool{false, true} {
				task.Out = &bytes.Buffer{}
				r := &task.Run{CheckOnly: checkOnly}
				err := run(r, func() (groups, error) { return f, nil })
				if err == nil || !strings.Contains(err.Error(), "the account the agent runs as") || len(f.calls) > 0 || r.Changed {
					t.Errorf("checkOnly %v: err %v calls %v changed %v", checkOnly, err, f.calls, r.Changed)
				}
			}
		})
	}
	// The agent is an administrator only through dadmins: removing that group locks it out.
	for name, in := range map[string]map[string]string{
		"pure drops the agent's group": {"name": "Administrators", "members": "bob", "state": "pure"},
		"absent removes it":            {"name": "Administrators", "members": "dadmins", "state": "absent"},
	} {
		t.Run(name, func(t *testing.T) {
			setInputs(t, in)
			f := newFake()
			f.members["Administrators"] = []string{"S-dadmins", "S-bob"}
			for _, checkOnly := range []bool{false, true} {
				task.Out = &bytes.Buffer{}
				r := &task.Run{CheckOnly: checkOnly}
				err := run(r, func() (groups, error) { return f, nil })
				if err == nil || !strings.Contains(err.Error(), "every group through which the agent's account is an administrator") || len(f.calls) > 0 || r.Changed {
					t.Errorf("checkOnly %v: err %v calls %v changed %v", checkOnly, err, f.calls, r.Changed)
				}
			}
		})
	}
	t.Run("the agent's group may go when the agent stays a member", func(t *testing.T) {
		setInputs(t, map[string]string{"name": "Administrators", "members": "dadmins", "state": "absent"})
		f := newFake()
		f.members["Administrators"] = []string{"S-agent", "S-dadmins"}
		task.Out = &bytes.Buffer{}
		if err := run(&task.Run{}, func() (groups, error) { return f, nil }); err != nil || strings.Join(f.calls, "|") != "remove S-dadmins" {
			t.Errorf("err %v calls %v", err, f.calls)
		}
	})
	t.Run("the agent's group in another group is not guarded", func(t *testing.T) {
		setInputs(t, map[string]string{"name": "MzGroup", "members": "alice", "state": "pure"})
		f := newFake()
		f.members["MzGroup"] = []string{"S-alice", "S-dadmins"}
		task.Out = &bytes.Buffer{}
		if err := run(&task.Run{}, func() (groups, error) { return f, nil }); err != nil || strings.Join(f.calls, "|") != "remove S-dadmins" {
			t.Errorf("err %v calls %v", err, f.calls)
		}
	})
	t.Run("last administrator", func(t *testing.T) {
		setInputs(t, map[string]string{"name": "Administrators", "members": "bob", "state": "absent"})
		f := newFake()
		f.members["Administrators"] = []string{"S-bob"}
		for _, checkOnly := range []bool{false, true} {
			task.Out = &bytes.Buffer{}
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, func() (groups, error) { return f, nil })
			if err == nil || !strings.Contains(err.Error(), "last member of Administrators") || len(f.calls) > 0 || r.Changed {
				t.Errorf("checkOnly %v: err %v calls %v changed %v", checkOnly, err, f.calls, r.Changed)
			}
		}
	})
}

func TestChangeFails(t *testing.T) {
	setInputs(t, map[string]string{"name": "MzGroup", "members": "carol"})
	f := newFake()
	f.fail = errors.New("access is denied (this needs an agent running as administrator)")
	var out bytes.Buffer
	task.Out = &out
	r := &task.Run{}
	err := run(r, func() (groups, error) { return f, nil })
	if err == nil || !strings.Contains(err.Error(), "needs an agent running as administrator") || !r.Changed {
		t.Errorf("err %v changed %v", err, r.Changed)
	}
	if output(out.String(), "added") != "" {
		t.Errorf("added output %q, want empty after the failed add", output(out.String(), "added"))
	}
}
