// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fakeGroups knows the accounts alice, bob and carol, by any case and with .\ or PC\ in front.
type fakeGroups struct {
	desc    map[string]string
	members map[string][]string // group to SIDs
	calls   []string
}

func (f *fakeGroups) Get(n string) (string, bool, error) { d, ok := f.desc[n]; return d, ok, nil }
func (f *fakeGroups) Create(n, d string) error {
	f.desc[n] = d
	f.calls = append(f.calls, "create "+n+" "+d)
	return nil
}
func (f *fakeGroups) SetDescription(n, d string) error {
	f.desc[n] = d
	f.calls = append(f.calls, "describe "+d)
	return nil
}
func (f *fakeGroups) Delete(n string) error {
	delete(f.desc, n)
	f.calls = append(f.calls, "delete "+n)
	return nil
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
	a = strings.ToLower(a)
	if a != "alice" && a != "bob" && a != "carol" {
		return member{}, errors.New("the account " + a + " is not found")
	}
	return member{"S-" + a, `PC\` + a}, nil
}
func (f *fakeGroups) AddMember(g, s string) error {
	f.members[g] = append(f.members[g], s)
	f.calls = append(f.calls, "add "+s)
	return nil
}
func (f *fakeGroups) RemoveMember(g, s string) error {
	f.members[g] = slices.DeleteFunc(f.members[g], func(x string) bool { return x == s })
	f.calls = append(f.calls, "remove "+s)
	return nil
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name      string
		inputs    map[string]string
		checkOnly bool
		calls     string
	}{
		{"create with members", map[string]string{"NAME": "Builders", "DESCRIPTION": "CI", "MEMBERS": "alice, .\\Bob"}, false, "create Builders CI|add S-alice|add S-bob"},
		{"exists", map[string]string{"NAME": "Devs"}, false, ""},
		{"same description", map[string]string{"NAME": "Devs", "DESCRIPTION": "developers"}, false, ""},
		{"new description", map[string]string{"NAME": "Devs", "DESCRIPTION": "the developers"}, false, "describe the developers"},
		{"add keeps others", map[string]string{"NAME": "Devs", "MEMBERS": "PC\\ALICE\ncarol"}, false, "add S-carol"},
		{"remove", map[string]string{"NAME": "Devs", "MEMBERS": "bob,carol", "MEMBERSACTION": "remove"}, false, "remove S-bob"},
		{"replace", map[string]string{"NAME": "Devs", "MEMBERS": "carol,alice", "MEMBERSACTION": "replace"}, false, "add S-carol|remove S-bob"},
		{"replace with none listed keeps the members", map[string]string{"NAME": "Devs", "MEMBERSACTION": "replace"}, false, ""},
		{"delete", map[string]string{"NAME": "Devs", "STATE": "absent"}, false, "delete Devs"},
		{"delete an absent one", map[string]string{"NAME": "Nope", "STATE": "absent"}, false, ""},
		{"checkOnly", map[string]string{"NAME": "New", "MEMBERS": "alice"}, true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fakeGroups{desc: map[string]string{"Devs": "developers"}, members: map[string][]string{"Devs": {"S-alice", "S-bob"}}}
			open := func() (groups, error) { return f, nil }
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, open); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != (tt.calls != "" || tt.checkOnly) {
				t.Errorf("calls %q changed %v, want %q", got, r.Changed, tt.calls)
			}
			f.calls = nil
			again := &task.Run{}
			if err := run(again, open); !tt.checkOnly && (err != nil || again.Changed) {
				t.Errorf("second run changed %v calls %v err %v", again.Changed, f.calls, err)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	for want, inputs := range map[string]map[string]string{
		"name is required": {},
		"is not valid":     {"NAME": `a\b`},
		"not one of":       {"NAME": "g", "MEMBERSACTION": "set"},
		"is not found":     {"NAME": "New", "MEMBERS": "alice,mallory"},
	} {
		t.Run(want, func(t *testing.T) {
			for k, v := range inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fakeGroups{desc: map[string]string{}, members: map[string][]string{}}
			err := run(&task.Run{}, func() (groups, error) { return f, nil })
			if err == nil || !strings.Contains(err.Error(), want) || len(f.calls) > 0 {
				t.Errorf("err %v calls %v, want %q and no change", err, f.calls, want)
			}
		})
	}
}
