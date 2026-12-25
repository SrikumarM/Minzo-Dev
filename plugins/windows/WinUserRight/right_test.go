// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fakePolicy: SeBackupPrivilege is held by admins and bob, SeServiceLogonRight by agent. Resolve knows
// alice, bob, carol, agent, admins and everyone (also as S-<name>); the agent runs as agent, in admins
// and everyone, unless user is set.
type fakePolicy struct {
	holders map[string][]string
	user    string
	calls   []string
	fail    error
}

func newFake() *fakePolicy {
	return &fakePolicy{user: "S-agent", holders: map[string][]string{
		"SeBackupPrivilege": {"S-admins", "S-bob"}, "SeServiceLogonRight": {"S-agent"}, "SeDenyNetworkLogonRight": {"S-guests"},
	}}
}

func (f *fakePolicy) Holders(right string) ([]member, error) {
	if strings.Contains(right, "Unknown") {
		return nil, fmt.Errorf("the input name is %q, which is not a right or privilege this machine knows", right)
	}
	var out []member
	for _, s := range f.holders[right] {
		out = append(out, member{s, `PC\` + strings.TrimPrefix(s, "S-")})
	}
	return out, nil
}
func (f *fakePolicy) Resolve(a string) (member, error) {
	if i := strings.LastIndex(a, `\`); i >= 0 {
		a = a[i+1:]
	}
	a = strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(a, "*"), "S-"))
	if !slices.Contains([]string{"alice", "bob", "carol", "agent", "admins", "everyone", "guests"}, a) {
		return member{}, errors.New("the account " + a + " is not found")
	}
	return member{"S-" + a, `PC\` + a}, nil
}
func (f *fakePolicy) Self() (string, []string, error) {
	return f.user, []string{"S-admins", "S-everyone"}, nil
}
func (f *fakePolicy) Add(right, sid string) error {
	f.calls = append(f.calls, "add "+sid)
	if f.fail != nil {
		return f.fail
	}
	f.holders[right] = append(f.holders[right], sid)
	return nil
}
func (f *fakePolicy) Remove(right, sid string) error {
	f.calls = append(f.calls, "remove "+sid)
	if f.fail != nil {
		return f.fail
	}
	f.holders[right] = slices.DeleteFunc(f.holders[right], func(x string) bool { return x == sid })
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
		outputs   string // added|removed
	}{
		{"add", map[string]string{"name": "SeBackupPrivilege", "users": "carol, bob", "action": "add"}, false, "add S-carol", `PC\carol|`},
		{"add held", map[string]string{"name": "SeBackupPrivilege", "users": "*S-admins", "action": "add"}, false, "", "|"},
		{"remove", map[string]string{"name": "SeBackupPrivilege", "users": "bob\ncarol", "action": "remove"}, false, "remove S-bob", `|PC\bob`},
		{"set is the default", map[string]string{"name": "SeBackupPrivilege", "users": "carol,admins"}, false, "add S-carol|remove S-bob", `PC\carol|PC\bob`},
		{"set already", map[string]string{"name": "SeBackupPrivilege", "users": "bob,admins,bob", "action": "set"}, false, "", "|"},
		{"right nobody holds", map[string]string{"name": "SeTcbPrivilege", "users": "alice", "action": "add"}, false, "add S-alice", `PC\alice|`},
		{"deny for others", map[string]string{"name": "SeDenyNetworkLogonRight", "users": "carol", "action": "add"}, false, "add S-carol", `PC\carol|`},
		{"remove a deny right", map[string]string{"name": "SeDenyNetworkLogonRight", "users": "guests", "action": "remove"}, false, "remove S-guests", `|PC\guests`},
		{"service logon given to more", map[string]string{"name": "SeServiceLogonRight", "users": "agent,carol", "action": "set"}, false, "add S-carol", `PC\carol|`},
		{"checkOnly", map[string]string{"name": "SeBackupPrivilege", "users": "carol", "action": "set"}, true, "", `PC\carol|PC\admins,PC\bob`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.inputs)
			f := newFake()
			var out bytes.Buffer
			task.Out = &out
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, func() (policy, error) { return f, nil }); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != (tt.calls != "" || tt.checkOnly) {
				t.Errorf("calls %q changed %v, want %q", got, r.Changed, tt.calls)
			}
			if g := output(out.String(), "added") + "|" + output(out.String(), "removed"); g != tt.outputs {
				t.Errorf("outputs %q, want %q", g, tt.outputs)
			}
			if tt.checkOnly && !strings.Contains(out.String(), `Would give SeBackupPrivilege to PC\carol`) {
				t.Errorf("checkOnly log lacks the Would line:\n%s", out.String())
			}
			f.calls = nil
			again := &task.Run{}
			if err := run(again, func() (policy, error) { return f, nil }); !tt.checkOnly && (err != nil || again.Changed) {
				t.Errorf("second run changed %v calls %v err %v", again.Changed, f.calls, err)
			}
		})
	}
}

func TestGuard(t *testing.T) {
	tests := []struct {
		name   string
		inputs map[string]string
		user   string
		want   string // part of the refusal, or "" for allowed
	}{
		{"deny to everyone", map[string]string{"name": "SeDenyNetworkLogonRight", "users": "everyone", "action": "add"}, "", "could lock the agent out"},
		{"deny set to the agent's group", map[string]string{"name": "SeDenyServiceLogonRight", "users": "guests,admins", "action": "set"}, "", "could lock the agent out"},
		{"deny to the agent itself", map[string]string{"name": "SeDenyBatchLogonRight", "users": "agent", "action": "add"}, "", "could lock the agent out"},
		{"deny case differs", map[string]string{"name": "SedenyInteractiveLogonRight", "users": "agent", "action": "add"}, "", "could lock the agent out"},
		{"deny already held by guests", map[string]string{"name": "SeDenyNetworkLogonRight", "users": "guests", "action": "add"}, "", ""},
		{"service logon taken from the agent", map[string]string{"name": "SeServiceLogonRight", "users": "agent", "action": "remove"}, "", "agent could not log on again"},
		{"service logon set without the agent", map[string]string{"name": "SeServiceLogonRight", "users": "carol", "action": "set"}, "", "agent could not log on again"},
		{"service logon set without the agent as system", map[string]string{"name": "SeServiceLogonRight", "users": "carol", "action": "set"}, "S-1-5-18", ""},
		{"batch logon kept through a group", map[string]string{"name": "SeBatchLogonRight", "users": "agent", "action": "remove"}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.inputs)
			for _, checkOnly := range []bool{false, true} {
				f := newFake()
				f.holders["SeBatchLogonRight"] = []string{"S-agent", "S-admins"}
				if tt.user != "" {
					f.user = tt.user
				}
				task.Out = &bytes.Buffer{}
				r := &task.Run{CheckOnly: checkOnly}
				err := run(r, func() (policy, error) { return f, nil })
				if tt.want == "" {
					if err != nil {
						t.Errorf("checkOnly %v: %v", checkOnly, err)
					}
					continue
				}
				if err == nil || !strings.Contains(err.Error(), tt.want) || len(f.calls) > 0 || r.Changed {
					t.Errorf("checkOnly %v: err %v calls %v changed %v", checkOnly, err, f.calls, r.Changed)
				}
			}
		})
	}
}

func TestChangeFails(t *testing.T) {
	setInputs(t, map[string]string{"name": "SeBackupPrivilege", "users": "carol", "action": "add"})
	f := newFake()
	f.fail = errors.New("access is denied (this needs an agent running as administrator)")
	task.Out = &bytes.Buffer{}
	r := &task.Run{}
	if err := run(r, func() (policy, error) { return f, nil }); err == nil || !strings.Contains(err.Error(), "needs an agent running as administrator") || !r.Changed {
		t.Errorf("err %v changed %v", err, r.Changed)
	}
}
