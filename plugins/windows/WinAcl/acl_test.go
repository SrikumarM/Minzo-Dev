// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

const (
	sidUser   = "S-1-5-21-1-2-3-1001"
	sidOther  = "S-1-5-21-1-2-3-1002"
	sidAdmins = "S-1-5-32-544"
	sidSystem = "S-1-5-18"
)

// fakeObjects keeps one security per path and acts as Windows does on a write: the inherited
// entries stay unless the list is protected.
type fakeObjects struct {
	sec   map[string]security
	calls []string
	fail  error
}

var accounts = map[string]string{"builder": sidUser, `.\builder`: sidUser, `pc\builder`: sidUser, "other": sidOther,
	`builtin\administrators`: sidAdmins, `nt authority\system`: sidSystem}

func (f *fakeObjects) Resolve(a string) (string, string, error) {
	if strings.HasPrefix(strings.ToUpper(a), "S-1-") {
		return strings.ToUpper(a), a, nil
	}
	if sid, ok := accounts[strings.ToLower(a)]; ok {
		return sid, a, nil
	}
	return "", "", fmt.Errorf("the account %s is not found", a)
}

func (f *fakeObjects) Get(p string) (security, error) {
	s, ok := f.sec[p]
	if !ok {
		return security{}, errors.New("read the security of " + p + ": not found")
	}
	s.Entries = append([]ace(nil), s.Entries...)
	return s, nil
}

func (f *fakeObjects) SetDACL(p string, explicit []ace, protected bool) error {
	f.calls = append(f.calls, fmt.Sprintf("dacl %v %v", protected, explicit))
	if f.fail != nil {
		return f.fail
	}
	s := f.sec[p]
	entries := append([]ace(nil), explicit...)
	if !protected {
		entries = append(entries, parentEntries...)
	}
	s.Entries, s.Protected = entries, protected
	f.sec[p] = s
	return nil
}

func (f *fakeObjects) SetOwner(p, sid string) error {
	f.calls = append(f.calls, "owner "+sid)
	if f.fail != nil {
		return f.fail
	}
	s := f.sec[p]
	s.Owner = sid
	f.sec[p] = s
	return nil
}

// parentEntries are what a folder inherits, as a profile's temp folder does.
var parentEntries = []ace{
	{Type: typeAllow, Flags: flagInherited | flagObject | flagContainer, Mask: 0x1F01FF, SID: sidSystem},
	{Type: typeAllow, Flags: flagInherited | flagObject | flagContainer, Mask: 0x1F01FF, SID: sidAdmins},
}

// paths makes a folder and a file under a temp folder and a fake holding their security.
func paths(t *testing.T) (dir, file string, f *fakeObjects) {
	t.Helper()
	tmp := t.TempDir()
	dir, file = filepath.Join(tmp, "app"), filepath.Join(tmp, "app.conf")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	f = &fakeObjects{sec: map[string]security{
		dir:  {Owner: sidUser, Entries: append([]ace(nil), parentEntries...)},
		file: {Owner: sidUser, Entries: []ace{{Type: typeAllow, Flags: flagInherited, Mask: 0x1F01FF, SID: sidSystem}}},
	}}
	return dir, file, f
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	// The agent applies the task.yaml defaults, so the tests send them too.
	for k, v := range map[string]string{"type": "allow", "state": "present", "propagation": "none", "inheritance": "keep"} {
		if _, ok := in[k]; !ok {
			t.Setenv("INPUT_"+task.EnvName(k), v)
		}
	}
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	userRX := ace{Type: typeAllow, Flags: flagObject | flagContainer, Mask: 0x1200A9, SID: sidUser}
	userDeny := ace{Type: typeDeny, Flags: flagObject | flagContainer, Mask: 0x116, SID: sidUser}
	tests := []struct {
		name      string
		onFile    bool
		explicit  []ace // the path's explicit entries before the run
		protected bool
		inputs    map[string]string
		checkOnly bool
		want      []ace // the explicit entries after the run
		wantProt  bool
		changed   bool
	}{
		{"add an allow entry", false, nil, false, map[string]string{"user": "builder", "rights": "ReadAndExecute"}, false, []ace{userRX}, false, true},
		{"already there", false, []ace{userRX}, false, map[string]string{"user": `.\builder`, "rights": "readandexecute"}, false, []ace{userRX}, false, false},
		{"by SID", false, []ace{userRX}, false, map[string]string{"user": sidUser, "rights": "0x1200a9"}, false, []ace{userRX}, false, false},
		{"rights set exactly, not added", false, []ace{userRX}, false, map[string]string{"user": "builder", "rights": "Read"},
			false, []ace{{Type: typeAllow, Flags: 3, Mask: 0x120089, SID: sidUser}}, false, true},
		{"duplicates merged", false, []ace{userRX, {Type: typeAllow, Flags: 3, Mask: 1, SID: sidUser}}, false, map[string]string{"user": "builder", "rights": "ReadAndExecute"},
			false, []ace{userRX}, false, true},
		{"other flags left alone", false, []ace{{Type: typeAllow, Mask: 0x120089, SID: sidUser}}, false, map[string]string{"user": "builder", "rights": "ReadAndExecute"},
			false, []ace{{Type: typeAllow, Mask: 0x120089, SID: sidUser}, userRX}, false, true},
		{"rights joined", false, nil, false, map[string]string{"user": "builder", "rights": "Read\nWrite, Delete"},
			false, []ace{{Type: typeAllow, Flags: 3, Mask: 0x120089 | 0x100116 | 0x110000, SID: sidUser}}, false, true},
		{"deny goes first", false, []ace{userRX}, false, map[string]string{"user": "builder", "rights": "Write", "type": "deny"},
			false, []ace{userDeny, userRX}, false, true},
		{"deny full control keeps synchronize", false, nil, false, map[string]string{"user": "other", "rights": "FullControl", "type": "deny"},
			false, []ace{{Type: typeDeny, Flags: 3, Mask: 0x1F01FF, SID: sidOther}}, false, true},
		{"containers only, no propagate", false, nil, false, map[string]string{"user": "builder", "rights": "Modify", "inherit": "containers", "propagation": "noPropagate"},
			false, []ace{{Type: typeAllow, Flags: flagContainer | flagNoPropagate, Mask: 0x1301BF, SID: sidUser}}, false, true},
		{"objects inherit only", false, nil, false, map[string]string{"user": "builder", "rights": "Modify", "inherit": "objects", "propagation": "inheritOnly"},
			false, []ace{{Type: typeAllow, Flags: flagObject | flagInheritOnly, Mask: 0x1301BF, SID: sidUser}}, false, true},
		{"this folder only", false, nil, false, map[string]string{"user": "builder", "rights": "Read", "inherit": "none"},
			false, []ace{{Type: typeAllow, Mask: 0x120089, SID: sidUser}}, false, true},
		{"file has no inheritance", true, nil, false, map[string]string{"user": "builder", "rights": "Modify"},
			false, []ace{{Type: typeAllow, Mask: 0x1301BF, SID: sidUser}}, false, true},
		{"remove", false, []ace{userDeny, userRX, {Type: typeAllow, Mask: 1, SID: sidUser}, {Type: typeAllow, Flags: 3, Mask: 1, SID: sidOther}}, false,
			map[string]string{"user": "builder", "state": "absent"}, false, []ace{userDeny, {Type: typeAllow, Flags: 3, Mask: 1, SID: sidOther}}, false, true},
		{"remove deny only", false, []ace{userDeny, userRX}, false, map[string]string{"user": "builder", "state": "absent", "type": "deny"},
			false, []ace{userRX}, false, true},
		{"nothing to remove", false, []ace{userRX}, false, map[string]string{"user": "other", "state": "absent"}, false, []ace{userRX}, false, false},
		{"inherited entries never removed", false, nil, false, map[string]string{"user": "NT AUTHORITY\\SYSTEM", "state": "absent"}, false, nil, false, false},
		{"disable and copy", false, []ace{userRX}, false, map[string]string{"inheritance": "disableCopy"},
			false, []ace{userRX, {Type: typeAllow, Flags: 3, Mask: 0x1F01FF, SID: sidSystem}, {Type: typeAllow, Flags: 3, Mask: 0x1F01FF, SID: sidAdmins}}, true, true},
		{"disable copy then remove the copied entry", false, nil, false, map[string]string{"inheritance": "disableCopy", "user": "nt authority\\system", "state": "absent"},
			false, []ace{{Type: typeAllow, Flags: 3, Mask: 0x1F01FF, SID: sidAdmins}}, true, true},
		{"disable and remove", false, []ace{userRX}, false, map[string]string{"inheritance": "disableRemove"}, false, []ace{userRX}, true, true},
		{"already protected", false, []ace{userRX}, true, map[string]string{"inheritance": "disableCopy"}, false, []ace{userRX}, true, false},
		{"enable", false, []ace{userRX}, true, map[string]string{"inheritance": "enable"}, false, []ace{userRX}, false, true},
		{"already enabled", false, []ace{userRX}, false, map[string]string{"inheritance": "enable"}, false, []ace{userRX}, false, false},
		{"kept entry of another type", false, []ace{{Type: 9, Raw: []byte{9, 0, 8, 0, 1, 2, 3, 4}}}, false, map[string]string{"user": "builder", "rights": "ReadAndExecute"},
			false, []ace{{Type: 9, Raw: []byte{9, 0, 8, 0, 1, 2, 3, 4}}, userRX}, false, true},
		{"checkOnly add", false, nil, false, map[string]string{"user": "builder", "rights": "ReadAndExecute"}, true, nil, false, true},
		{"checkOnly disable", false, nil, false, map[string]string{"inheritance": "disableRemove"}, true, nil, false, true},
		{"checkOnly nothing", false, []ace{userRX}, false, map[string]string{"user": "builder", "rights": "ReadAndExecute"}, true, []ace{userRX}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, file, f := paths(t)
			p := dir
			if tt.onFile {
				p = file
			}
			s := f.sec[p]
			s.Entries = append(append([]ace(nil), tt.explicit...), s.Entries...)
			s.Protected = tt.protected
			if tt.protected {
				s.Entries = tt.explicit
			}
			f.sec[p] = s
			in := map[string]string{"path": p}
			for k, v := range tt.inputs {
				in[k] = v
			}
			setInputs(t, in)
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f); err != nil {
				t.Fatal(err)
			}
			if r.Changed != tt.changed {
				t.Errorf("changed %v, want %v", r.Changed, tt.changed)
			}
			if tt.checkOnly && len(f.calls) > 0 {
				t.Errorf("checkOnly made calls %v", f.calls)
			}
			got := f.sec[p]
			var explicit []ace
			for _, e := range got.Entries {
				if !e.inherited() {
					explicit = append(explicit, e)
				}
			}
			if fmt.Sprint(explicit) != fmt.Sprint(tt.want) || !tt.checkOnly && got.Protected != tt.wantProt {
				t.Errorf("explicit %v protected %v, want %v %v", explicit, got.Protected, tt.want, tt.wantProt)
			}
			if !tt.checkOnly {
				f.calls = nil
				again := &task.Run{}
				if err := run(again, f); err != nil || again.Changed || len(f.calls) > 0 {
					t.Errorf("second run changed %v calls %v err %v", again.Changed, f.calls, err)
				}
			}
		})
	}
}

func TestOwner(t *testing.T) {
	task.Out = io.Discard
	dir, _, f := paths(t)
	setInputs(t, map[string]string{"path": dir, "owner": "BUILTIN\\Administrators"})
	r := &task.Run{CheckOnly: true}
	if err := run(r, f); err != nil || !r.Changed || len(f.calls) > 0 {
		t.Fatalf("checkOnly: changed %v calls %v err %v", r.Changed, f.calls, err)
	}
	r = &task.Run{}
	if err := run(r, f); err != nil || !r.Changed || f.sec[dir].Owner != sidAdmins {
		t.Fatalf("changed %v owner %s err %v", r.Changed, f.sec[dir].Owner, err)
	}
	f.calls = nil
	r = &task.Run{}
	if err := run(r, f); err != nil || r.Changed || len(f.calls) > 0 {
		t.Errorf("second run: changed %v calls %v err %v", r.Changed, f.calls, err)
	}
}

// TestOwnerAfterAccess: the access list is written before the owner, so an owner change cannot take away the right to write it.
func TestOwnerAfterAccess(t *testing.T) {
	task.Out = io.Discard
	dir, _, f := paths(t)
	setInputs(t, map[string]string{"path": dir, "owner": "other", "user": "builder", "rights": "Modify"})
	if err := run(&task.Run{}, f); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 || !strings.HasPrefix(f.calls[0], "dacl") || f.calls[1] != "owner "+sidOther {
		t.Errorf("calls %v", f.calls)
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	dir, _, _ := paths(t)
	for want, in := range map[string]map[string]string{
		"no access list":                {"user": "builder", "rights": "Read"},
		"needs an agent running as adm": {"owner": "other"},
		"not found":                     {"user": "nobody", "rights": "Read"},
	} {
		t.Run(want, func(t *testing.T) {
			_, _, f := paths(t)
			f.sec[dir] = security{Owner: sidUser, NullDACL: want == "no access list"}
			if want == "needs an agent running as adm" {
				f.fail = errors.New("set the owner: Access is denied. (this needs an agent running as administrator, or one that owns the path)")
			}
			in["path"] = dir
			setInputs(t, in)
			err := run(&task.Run{}, f)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err %v, want %q", err, want)
			}
		})
	}
}

func TestRightMasks(t *testing.T) {
	// As icacls shows them: (M), (RX), (R), (W), (F).
	for in, want := range map[string]uint32{"Modify": 0x1301BF, "ReadAndExecute": 0x1200A9, "Read": 0x120089, "Write": 0x100116, "FullControl": 0x1F01FF} {
		if got, err := parseRights([]string{in}, false); err != nil || got != want {
			t.Errorf("%s = 0x%x %v, want 0x%x", in, got, err, want)
		}
	}
	if got, _ := parseRights([]string{"Modify"}, true); got != 0x301BF {
		t.Errorf("deny Modify = 0x%x, want 0x301bf without SYNCHRONIZE", got)
	}
	if got, _ := parseRights([]string{"0x100116"}, true); got != 0x100116 {
		t.Errorf("a hex mask is taken as written, got 0x%x", got)
	}
}

// TestFollow: with follow a link is changed through to its folder; the second run changes nothing.
func TestFollow(t *testing.T) {
	task.Out = io.Discard
	dir, _, f := paths(t)
	link := filepath.Join(filepath.Dir(dir), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	f.sec[real] = f.sec[dir]
	setInputs(t, map[string]string{"path": link, "owner": "other", "follow": "true"})
	for i, want := range []bool{true, false} {
		r := &task.Run{}
		if err := run(r, f); err != nil || r.Changed != want || f.sec[real].Owner != sidOther {
			t.Fatalf("run %d: changed %v owner %s err %v", i+1, r.Changed, f.sec[real].Owner, err)
		}
	}
	if _, ok := f.sec[link]; ok {
		t.Error("the link itself was changed")
	}
}

// TestDisableCopyRawEntry: a raw entry copied by disableCopy loses the inherited flag in its bytes too,
// as buildACL writes those bytes; the entry read before is left as it was.
func TestDisableCopyRawEntry(t *testing.T) {
	task.Out = io.Discard
	dir, _, f := paths(t)
	raw := []byte{9, flagInherited | flagObject, 8, 0, 1, 2, 3, 4}
	s := f.sec[dir]
	s.Entries = append(s.Entries, ace{Type: 9, Flags: flagInherited | flagObject, Raw: raw})
	f.sec[dir] = s
	setInputs(t, map[string]string{"path": dir, "inheritance": "disableCopy"})
	if err := run(&task.Run{}, f); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, e := range f.sec[dir].Entries {
		if e.Raw != nil {
			found = true
			if e.Flags != flagObject || e.Raw[1] != flagObject {
				t.Errorf("raw entry flags %#x, header byte %#x; want %#x in both", e.Flags, e.Raw[1], flagObject)
			}
		}
	}
	if !found || raw[1] != flagInherited|flagObject {
		t.Errorf("raw entry kept %v, original bytes %v", found, raw)
	}
}
