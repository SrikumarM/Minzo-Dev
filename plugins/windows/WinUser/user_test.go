// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

type fakeUser struct {
	a        account
	password string
	groups   []string
}

type fakeUsers struct {
	u      map[string]*fakeUser
	calls  []string
	logons int // password tests, kept apart from calls as they change nothing
}

func (f *fakeUsers) Get(n string) (account, bool, error) {
	if u, ok := f.u[n]; ok {
		return u.a, true, nil
	}
	return account{}, false, nil
}
func (f *fakeUsers) Create(n, p string, a account) error {
	f.u[n] = &fakeUser{a: a, password: p, groups: []string{"Users"}} // as Windows does
	f.calls = append(f.calls, fmt.Sprintf("create %+v", a))
	return nil
}
func (f *fakeUsers) Update(n string, a account) error {
	f.u[n].a = a
	f.calls = append(f.calls, fmt.Sprintf("update %+v", a))
	return nil
}
func (f *fakeUsers) SetPassword(n, p string) error {
	f.u[n].password = p
	f.calls = append(f.calls, "password")
	return nil
}
func (f *fakeUsers) SetPasswordExpired(n string, e bool) error {
	f.u[n].a.PasswordExpired = e
	f.calls = append(f.calls, fmt.Sprintf("expired %v", e))
	return nil
}
func (f *fakeUsers) PasswordMatches(n, p string) (bool, error) {
	f.logons++
	return f.u[n].password == p, nil
}
func (f *fakeUsers) Delete(n string) error {
	delete(f.u, n)
	f.calls = append(f.calls, "delete")
	return nil
}
func (f *fakeUsers) Groups(n string) ([]string, error) { return f.u[n].groups, nil }
func (f *fakeUsers) AddToGroup(g, n string) error {
	f.u[n].groups = append(f.u[n].groups, g)
	f.calls = append(f.calls, "join "+g)
	return nil
}
func (f *fakeUsers) RemoveFromGroup(g, n string) error {
	f.u[n].groups = slices.DeleteFunc(f.u[n].groups, func(x string) bool { return strings.EqualFold(x, g) })
	f.calls = append(f.calls, "leave "+g)
	return nil
}

func newFake() *fakeUsers {
	return &fakeUsers{u: map[string]*fakeUser{"builder": {a: account{FullName: "Build", Description: "CI", NeverExpires: true},
		password: "old", groups: []string{"Users", "Remote Desktop Users"}}}}
}

func TestRun(t *testing.T) {
	tests := []struct {
		name      string
		inputs    map[string]string
		checkOnly bool
		calls     string
	}{
		{"create", map[string]string{"NAME": "svc", "PASSWORD": "p w;1", "FULLNAME": "Service", "ACCOUNTDISABLED": "true", "GROUPS": "Users, Admins"}, false,
			"create {FullName:Service Description: NeverExpires:false CannotChange:false Disabled:true HomeDir: Script: Profile: Locked:false PasswordExpired:false}|join Admins"},
		{"create with groups replace", map[string]string{"NAME": "svc", "PASSWORD": "x", "GROUPS": "Admins", "GROUPSACTION": "replace"}, false,
			"create {FullName: Description: NeverExpires:false CannotChange:false Disabled:false HomeDir: Script: Profile: Locked:false PasswordExpired:false}|join Admins|leave Users"},
		{"nothing left out changes", map[string]string{"NAME": "builder"}, false, ""},
		{"same values", map[string]string{"NAME": "builder", "FULLNAME": "Build", "PASSWORDNEVEREXPIRES": "true", "ACCOUNTDISABLED": "false", "PASSWORD": "new"}, false, ""},
		{"one flag and the description", map[string]string{"NAME": "builder", "DESCRIPTION": "the CI", "PASSWORDNEVEREXPIRES": "false"}, false,
			"update {FullName:Build Description:the CI NeverExpires:false CannotChange:false Disabled:false HomeDir: Script: Profile: Locked:false PasswordExpired:false}"},
		{"password always", map[string]string{"NAME": "builder", "PASSWORD": "new", "UPDATEPASSWORD": "always"}, false, "password"},
		{"same password always", map[string]string{"NAME": "builder", "PASSWORD": "old", "UPDATEPASSWORD": "always"}, false, ""},
		{"groups add without case", map[string]string{"NAME": "builder", "GROUPS": "users,Admins"}, false, "join Admins"},
		{"groups remove", map[string]string{"NAME": "builder", "GROUPS": "remote desktop users, Admins", "GROUPSACTION": "remove"}, false, "leave remote desktop users"},
		{"groups replace", map[string]string{"NAME": "builder", "GROUPS": "Admins,Users", "GROUPSACTION": "replace"}, false, "join Admins|leave Remote Desktop Users"},
		{"delete", map[string]string{"NAME": "builder", "STATE": "absent"}, false, "delete"},
		{"delete an absent one", map[string]string{"NAME": "nope", "STATE": "absent"}, false, ""},
		{"create with paths and an expired password", map[string]string{"NAME": "svc", "PASSWORD": "Pw-77q", "HOMEDIRECTORY": `\\fs\home\svc`, "LOGINSCRIPT": "logon.bat",
			"PROFILE": `C:\Profiles\svc`, "PASSWORDEXPIRED": "true"}, false,
			`create {FullName: Description: NeverExpires:false CannotChange:false Disabled:false HomeDir:\\fs\home\svc Script:logon.bat Profile:C:\Profiles\svc Locked:false PasswordExpired:false}|expired true`},
		{"paths that differ", map[string]string{"NAME": "builder", "HOMEDIRECTORY": `D:\home`, "LOGINSCRIPT": "a.cmd", "PROFILE": `D:\p`}, false,
			`update {FullName:Build Description:CI NeverExpires:true CannotChange:false Disabled:false HomeDir:D:\home Script:a.cmd Profile:D:\p Locked:false PasswordExpired:false}`},
		{"expire the password", map[string]string{"NAME": "builder", "PASSWORDEXPIRED": "true", "PASSWORDNEVEREXPIRES": "false"}, false,
			"update {FullName:Build Description:CI NeverExpires:false CannotChange:false Disabled:false HomeDir: Script: Profile: Locked:false PasswordExpired:false}|expired true"},
		{"expiry after the new password", map[string]string{"NAME": "builder", "PASSWORD": "new", "UPDATEPASSWORD": "always", "PASSWORDEXPIRED": "true", "PASSWORDNEVEREXPIRES": "false"}, false,
			"update {FullName:Build Description:CI NeverExpires:false CannotChange:false Disabled:false HomeDir: Script: Profile: Locked:false PasswordExpired:false}|password|expired true"},
		{"passwordExpired false on a fresh password", map[string]string{"NAME": "builder", "PASSWORDEXPIRED": "false"}, false, ""},
		{"accountLocked false on an unlocked account", map[string]string{"NAME": "builder", "ACCOUNTLOCKED": "false"}, false, ""},
		{"checkOnly expire", map[string]string{"NAME": "builder", "PASSWORDEXPIRED": "true", "PASSWORDNEVEREXPIRES": "false"}, true, ""},
		{"checkOnly create", map[string]string{"NAME": "svc", "PASSWORD": "x", "GROUPS": "Users"}, true, ""},
		{"checkOnly update", map[string]string{"NAME": "builder", "ACCOUNTDISABLED": "true", "PASSWORD": "new", "UPDATEPASSWORD": "always"}, true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			var log bytes.Buffer
			task.Out = &log
			f := newFake()
			open := func() (users, error) { return f, nil }
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, open); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != (tt.calls != "" || tt.checkOnly) {
				t.Errorf("calls %q changed %v, want %q", got, r.Changed, tt.calls)
			}
			if p := tt.inputs["PASSWORD"]; p != "" {
				// The password appears once, in the setsecret command, and nowhere else in the log.
				if !strings.HasPrefix(log.String(), "##mz[task.setsecret]"+task.Escape(p)+"\n") || strings.Count(log.String(), task.Escape(p)) != 1 {
					t.Errorf("password not masked first or logged again:\n%s", log.String())
				}
			}
			f.calls = nil
			again := &task.Run{}
			if err := run(again, open); !tt.checkOnly && (err != nil || again.Changed) {
				t.Errorf("second run changed %v calls %v err %v", again.Changed, f.calls, err)
			}
		})
	}
}

// TestCheckOnlyMakesNoLogon: a failed test logon counts toward the lockout, so check only never tests the password.
func TestCheckOnlyMakesNoLogon(t *testing.T) {
	var log bytes.Buffer
	task.Out = &log
	t.Setenv("INPUT_NAME", "builder")
	t.Setenv("INPUT_PASSWORD", "new")
	t.Setenv("INPUT_UPDATEPASSWORD", "always")
	f := newFake()
	r := &task.Run{CheckOnly: true}
	if err := run(r, func() (users, error) { return f, nil }); err != nil {
		t.Fatal(err)
	}
	if f.logons != 0 || r.Changed || !strings.Contains(log.String(), "does not test the password of builder") {
		t.Errorf("logons %d changed %v, log:\n%s", f.logons, r.Changed, log.String())
	}
	if err := run(&task.Run{}, func() (users, error) { return f, nil }); err != nil || f.logons != 1 || f.u["builder"].password != "new" {
		t.Errorf("real run: err %v logons %d password %q", err, f.logons, f.u["builder"].password)
	}
}

func TestRunErrors(t *testing.T) {
	for want, inputs := range map[string]map[string]string{
		"name is required":   {},
		"is not valid":       {"NAME": "a/b"},
		"not valid: at most": {"NAME": "abcdefghijklmnopqrstu"},
		"not true or false":  {"NAME": "builder", "ACCOUNTDISABLED": "yes"},
		"not one of":         {"NAME": "builder", "UPDATEPASSWORD": "never"},
		"needs a password":   {"NAME": "svc"},
	} {
		t.Run(want, func(t *testing.T) {
			task.Out = &bytes.Buffer{}
			for k, v := range inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := newFake()
			err := run(&task.Run{}, func() (users, error) { return f, nil })
			if err == nil || !strings.Contains(err.Error(), want) || len(f.calls) > 0 {
				t.Errorf("err %v calls %v, want %q and no change", err, f.calls, want)
			}
		})
	}
}

func TestUnlockAndClearExpiry(t *testing.T) {
	task.Out = &bytes.Buffer{}
	f := newFake()
	f.u["builder"].a.Locked, f.u["builder"].a.PasswordExpired = true, true
	open := func() (users, error) { return f, nil }
	t.Setenv("INPUT_NAME", "builder")
	if err := run(&task.Run{}, open); err != nil || len(f.calls) > 0 || !f.u["builder"].a.Locked {
		t.Fatalf("a run without the inputs unlocked: calls %v err %v", f.calls, err)
	}
	t.Setenv("INPUT_ACCOUNTLOCKED", "false")
	t.Setenv("INPUT_PASSWORDEXPIRED", "false")
	r := &task.Run{}
	if err := run(r, open); err != nil || !r.Changed || f.u["builder"].a.Locked || f.u["builder"].a.PasswordExpired {
		t.Fatalf("calls %v err %v account %+v", f.calls, err, f.u["builder"].a)
	}
	if want := "update {FullName:Build Description:CI NeverExpires:true CannotChange:false Disabled:false HomeDir: Script: Profile: Locked:false PasswordExpired:true}|expired false"; strings.Join(f.calls, "|") != want {
		t.Errorf("calls %q, want %q", strings.Join(f.calls, "|"), want)
	}
	f.calls = nil
	if r := (&task.Run{}); run(r, open) != nil || r.Changed || len(f.calls) > 0 {
		t.Errorf("second run: calls %v", f.calls)
	}
}
