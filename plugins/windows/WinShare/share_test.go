// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake holds shares and knows the accounts alice, bob and carol, by any case and with .\ or PC\ in front,
// and Everyone. Find and Resolve are reads; every other call is recorded as a change.
type fake struct {
	shares   []share
	calls    []string
	findErr  error
	readyErr error
}

func (f *fake) Ready() error                 { return f.readyErr }
func (f *fake) Find(string) ([]share, error) { return f.shares, f.findErr }
func (f *fake) Resolve(a string) (member, error) {
	if i := strings.LastIndex(a, `\`); i >= 0 {
		a = a[i+1:]
	}
	switch a = strings.ToLower(a); a {
	case "alice", "bob", "carol":
		return member{"S-" + a, `PC\` + a}, nil
	case "everyone":
		return member{"S-1-1-0", "Everyone"}, nil
	}
	return member{}, errors.New("the account " + a + " is not found")
}
func (f *fake) Create(p map[string]any) error {
	f.calls = append(f.calls, "create "+show(p))
	return nil
}
func (f *fake) Set(n, scope string, p map[string]any) error {
	f.calls = append(f.calls, "set "+n+at(scope)+" "+show(p))
	return nil
}
func (f *fake) Access(n, scope, op, sid, right string) error {
	f.calls = append(f.calls, strings.TrimSpace(fmt.Sprintf("%s %s %s", op, sid, right))+at(scope))
	return nil
}
func (f *fake) Remove(n, scope string) error {
	f.calls = append(f.calls, "remove "+n+at(scope))
	return nil
}

// at marks a call made with a scope.
func at(scope string) string {
	if scope == "" {
		return ""
	}
	return "@" + scope
}

// show writes params in a stable order.
func show(p map[string]any) string {
	var s []string
	for k, v := range p {
		s = append(s, fmt.Sprintf("%s=%v", k, v))
	}
	sort.Strings(s)
	return strings.Join(s, " ")
}

func builds(dir string) share {
	return share{Name: "Builds", Path: dir, Description: "drops", CachingMode: "Manual", Access: []ace{
		{"S-alice", `PC\alice`, "Allow", "Full"},
		{"S-1-1-0", "Everyone", "Allow", "Read"},
	}}
}

func TestRun(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	tests := []struct {
		name      string
		shares    []share
		inputs    map[string]string
		checkOnly bool
		calls     string
		changed   bool
	}{
		{"create with defaults", nil, nil, false, "create Name=Builds Path=" + dir, true},
		{"create with every setting", nil, map[string]string{"description": "d", "cachingMode": "none", "encryptData": "true",
			"fullAccess": "alice", "changeAccess": `.\bob`, "readAccess": "Everyone", "denyAccess": "carol"}, false,
			"create CachingMode=None ChangeAccess=[S-bob] Description=d EncryptData=true FullAccess=[S-alice] Name=Builds NoAccess=[S-carol] Path=" + dir + " ReadAccess=[S-1-1-0]", true},
		{"checkOnly create changes nothing", nil, nil, true, "", true},
		{"the same share is kept", []share{builds(dir)}, map[string]string{"description": "drops", "cachingMode": "MANUAL", "encryptData": "false",
			"fullAccess": "PC\\Alice", "readAccess": "everyone"}, false, "", false},
		{"a trailing backslash is the same folder", []share{builds(dir + `\`)}, nil, false, "", false},
		{"empty optional inputs keep everything", []share{builds(dir)}, nil, false, "", false},
		{"only differing settings are set", []share{builds(dir)}, map[string]string{"description": "new", "cachingMode": "manual", "encryptData": "true"}, false,
			"set Builds Description=new EncryptData=true", true},
		{"full list replaces holders of full", []share{builds(dir)}, map[string]string{"fullAccess": "bob"}, false,
			"grant S-bob Full|revoke S-alice", true},
		{"moving an account between rights grants without revoking", []share{builds(dir)}, map[string]string{"fullAccess": "bob", "readAccess": "alice, everyone"}, false,
			"grant S-bob Full|grant S-alice Read", true},
		{"a duplicate in one list is one account", []share{builds(dir)}, map[string]string{"fullAccess": "alice\n.\\alice"}, false, "", false},
		{"read list removes Everyone", []share{builds(dir)}, map[string]string{"readAccess": "bob"}, false, "grant S-bob Read|revoke S-1-1-0", true},
		{"deny list blocks and unblocks", []share{{Name: "Builds", Path: dir, Access: []ace{{"S-bob", `PC\bob`, "Deny", "Full"}}}},
			map[string]string{"denyAccess": "carol"}, false, "block S-carol|unblock S-bob", true},
		{"denied account in the list is kept", []share{{Name: "Builds", Path: dir, Access: []ace{{"S-bob", `PC\bob`, "Deny", "Full"}}}},
			map[string]string{"denyAccess": "bob"}, false, "", false},
		{"a custom right is granted again", []share{{Name: "Builds", Path: dir, Access: []ace{{"S-alice", `PC\alice`, "Allow", "Custom"}}}},
			map[string]string{"fullAccess": "alice"}, false, "grant S-alice Full", true},
		{"checkOnly change changes nothing", []share{builds(dir)}, map[string]string{"fullAccess": "bob", "description": "x"}, true, "", true},
		{"another folder with force recreates", []share{builds(other)}, map[string]string{"force": "true", "fullAccess": "alice"}, false,
			"remove Builds|create FullAccess=[S-alice] Name=Builds Path=" + dir, true},
		{"absent removes", []share{builds(dir)}, map[string]string{"state": "absent"}, false, "remove Builds", true},
		{"absent without path or folder", []share{builds(`C:\gone`)}, map[string]string{"state": "absent", "path": ""}, false, "remove Builds", true},
		{"absent is kept", nil, map[string]string{"state": "absent"}, false, "", false},
		{"checkOnly absent changes nothing", []share{builds(dir)}, map[string]string{"state": "absent"}, true, "", true},
		{"list true allows listing", []share{builds(dir)}, map[string]string{"list": "true"}, false, "set Builds FolderEnumerationMode=Unrestricted", true},
		{"list false is access based", []share{func() share { b := builds(dir); b.FolderEnumerationMode = "AccessBased"; return b }()},
			map[string]string{"list": "false"}, false, "", false},
		{"create with list", nil, map[string]string{"list": "false"}, false, "create FolderEnumerationMode=AccessBased Name=Builds Path=" + dir, true},
		{"ruleAction add grants and revokes nothing", []share{builds(dir)}, map[string]string{"fullAccess": "bob", "readAccess": "carol", "ruleAction": "add"}, false,
			"grant S-bob Full|grant S-carol Read", true},
		{"ruleAction add keeps what is there", []share{builds(dir)}, map[string]string{"fullAccess": "alice", "ruleAction": "add"}, false, "", false},
		{"ruleAction add denies without unblocking", []share{{Name: "Builds", Path: dir, Access: []ace{{"S-bob", `PC\bob`, "Deny", "Full"}}}},
			map[string]string{"denyAccess": "carol", "ruleAction": "add"}, false, "block S-carol", true},
		{"ruleAction add revokes an account it denies", []share{builds(dir)}, map[string]string{"fullAccess": "bob", "denyAccess": "alice", "ruleAction": "add"}, false,
			"grant S-bob Full|revoke S-alice|block S-alice", true},
		{"ruleAction set is the default", []share{builds(dir)}, map[string]string{"fullAccess": "bob", "ruleAction": "set"}, false,
			"grant S-bob Full|revoke S-alice", true},
		{"scopeName picks the share", []share{func() share { b := builds(other); b.ScopeName = "*"; return b }(), func() share { b := builds(dir); b.ScopeName = "FS01"; return b }()},
			map[string]string{"scopeName": "fs01", "description": "new"}, false, "set Builds@fs01 Description=new", true},
		{"scopeName creates in the scope", []share{func() share { b := builds(other); b.ScopeName = "*"; return b }()},
			map[string]string{"scopeName": "fs01"}, false, "create Name=Builds Path=" + dir + " ScopeName=fs01", true},
		{"scopeName removes in the scope", []share{func() share { b := builds(dir); b.ScopeName = "FS01"; return b }()},
			map[string]string{"scopeName": "fs01", "state": "absent"}, false, "remove Builds@fs01", true},
		{"scopeName grants in the scope", []share{func() share { b := builds(dir); b.ScopeName = "fs01"; return b }()},
			map[string]string{"scopeName": "fs01", "fullAccess": "alice, bob"}, false, "grant S-bob Full@fs01", true},
		{"scopeName absent elsewhere is kept", []share{func() share { b := builds(dir); b.ScopeName = "*"; return b }()},
			map[string]string{"scopeName": "fs01", "state": "absent"}, false, "", false},
		{"an administrative share in its state is read", []share{{Name: "Builds", Path: dir, CachingMode: "Manual", Special: true}}, nil, false, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			task.Out = io.Discard
			t.Setenv("INPUT_NAME", "Builds")
			t.Setenv("INPUT_PATH", dir)
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+task.EnvName(k), v)
			}
			f := &fake{shares: tt.shares}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
		})
	}
}

// TestRunErrors covers the failures that need the share's state; invalid_test.go has the bad inputs.
func TestRunErrors(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name   string
		shares []share
		inputs map[string]string
		want   string
	}{
		{"another folder without force", []share{builds(t.TempDir())}, nil, "set the input force to true"},
		{"several scopes", []share{builds(dir), builds(dir)}, nil, "2 shares are named Builds"},
		{"administrative share would change", []share{{Name: "Builds", Path: dir, Special: true}}, map[string]string{"description": "x"}, "administrative share"},
		{"administrative share would be removed", []share{{Name: "Builds", Path: dir, Special: true}}, map[string]string{"state": "absent"}, "administrative share"},
		{"administrative share would be recreated", []share{{Name: "Builds", Path: `C:\`, Special: true}}, map[string]string{"force": "true"}, "administrative share"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			task.Out = io.Discard
			t.Setenv("INPUT_NAME", "Builds")
			t.Setenv("INPUT_PATH", dir)
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+task.EnvName(k), v)
			}
			for _, checkOnly := range []bool{false, true} {
				f := &fake{shares: tt.shares}
				err := run(&task.Run{CheckOnly: checkOnly}, f)
				if err == nil || !strings.Contains(err.Error(), tt.want) || len(f.calls) > 0 {
					t.Errorf("checkOnly %v: err %v calls %q, want %q and no calls", checkOnly, err, f.calls, tt.want)
				}
			}
		})
	}
	t.Run("a failed read fails the step", func(t *testing.T) {
		t.Setenv("INPUT_NAME", "Builds")
		t.Setenv("INPUT_PATH", dir)
		f := &fake{findErr: errors.New("powershell.exe: executable file not found")}
		if err := run(&task.Run{}, f); err == nil || !strings.Contains(err.Error(), "powershell.exe") || len(f.calls) > 0 {
			t.Errorf("err %v calls %q", err, f.calls)
		}
	})
}

// TestSecondRun: a fake that applies its changes reports nothing to change on the second run.
func TestSecondRun(t *testing.T) {
	dir := t.TempDir()
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "Builds")
	t.Setenv("INPUT_PATH", dir)
	t.Setenv("INPUT_FULLACCESS", "bob")
	t.Setenv("INPUT_READACCESS", "alice")
	t.Setenv("INPUT_DENYACCESS", "carol")
	t.Setenv("INPUT_DESCRIPTION", "new")
	f := &fake{shares: []share{builds(dir)}}
	if err := run(&task.Run{}, f); err != nil {
		t.Fatal(err)
	}
	// What Windows holds after the calls of the first run.
	f.shares = []share{{Name: "Builds", Path: dir, Description: "new", CachingMode: "Manual", Access: []ace{
		{"S-bob", `PC\bob`, "Allow", "Full"}, {"S-alice", `PC\alice`, "Allow", "Read"}, {"S-carol", `PC\carol`, "Deny", "Full"}}}}
	f.calls = nil
	r := &task.Run{}
	if err := run(r, f); err != nil || r.Changed || len(f.calls) > 0 {
		t.Errorf("second run: err %v changed %v calls %q", err, r.Changed, f.calls)
	}
}

// TestNotReady: an agent that cannot make the change, such as one that is not an administrator, fails before
// it, so the step reports no change; checkOnly still reports it.
func TestNotReady(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "Builds")
	t.Setenv("INPUT_PATH", t.TempDir())
	notReady := errors.New("this change needs an agent running as administrator")
	f := &fake{}
	f.readyErr = notReady
	r := &task.Run{}
	if err := run(r, f); !errors.Is(err, notReady) || r.Changed || len(f.calls) > 0 {
		t.Errorf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	r = &task.Run{CheckOnly: true}
	if err := run(r, f); err != nil || !r.Changed {
		t.Errorf("checkOnly: err %v, changed %v", err, r.Changed)
	}
}
