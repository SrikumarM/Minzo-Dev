// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

const (
	sidUser  = "S-1-5-21-1-2-3-1001"
	sidOther = "S-1-5-21-1-2-3-1002"
	key      = `MACHINE\SOFTWARE\Minzo`
)

// fakeObjects keeps one audit list per path and acts as Windows does on a write: the inherited entries stay.
type fakeObjects struct {
	lists map[string]sacl
	calls []string
	fail  error
}

var accounts = map[string]string{"builder": sidUser, `.\builder`: sidUser, "other": sidOther, "everyone": "S-1-1-0"}

func (f *fakeObjects) Resolve(a string) (string, string, error) {
	if strings.HasPrefix(strings.ToUpper(a), "S-1-") {
		return strings.ToUpper(a), a, nil
	}
	if sid, ok := accounts[strings.ToLower(a)]; ok {
		return sid, a, nil
	}
	return "", "", fmt.Errorf("the account %s is not found", a)
}

func (f *fakeObjects) Get(p string, registry bool) (sacl, error) {
	s, ok := f.lists[p]
	if !ok {
		return sacl{}, fmt.Errorf("the input path %q does not exist", p)
	}
	s.Entries = slices.Clone(s.Entries)
	return s, nil
}

func (f *fakeObjects) Set(p string, registry bool, explicit []ace, protected bool) error {
	f.calls = append(f.calls, fmt.Sprintf("set %s %v %v %v", p, registry, protected, explicit))
	if f.fail != nil {
		return f.fail
	}
	s := f.lists[p]
	var inherited []ace
	for _, e := range s.Entries {
		if e.Flags&flagInherited != 0 {
			inherited = append(inherited, e)
		}
	}
	s.Entries = append(slices.Clone(explicit), inherited...)
	s.Protected = protected
	f.lists[p] = s
	return nil
}

func (f *fakeObjects) open() (objects, error) { return f, nil }

// paths makes a folder and a file in a temp folder.
func paths(t testing.TB) (dir, file string) {
	tmp := t.TempDir()
	dir, file = filepath.Join(tmp, "audit"), filepath.Join(tmp, "app.conf")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, file
}

func setInputs(t testing.TB, in map[string]string) {
	for _, k := range []string{"path", "user", "rights", "inheritanceFlags", "propagationFlags", "auditFlags", "state"} {
		t.Setenv("INPUT_"+task.EnvName(k), in[k])
	}
}

const ciOI = flagContainer | flagObject

func audit(sid string, flags byte, mask uint32) ace {
	return ace{Type: typeAudit, Flags: flags, Mask: mask, SID: sid}
}

func TestRun(t *testing.T) {
	inherited := audit(sidOther, flagInherited|ciOI|flagSuccess, 0x1f01ff)
	raw := ace{Type: 0x11, Flags: 0, Raw: []byte{0x11, 0, 20, 0, 1, 0, 0, 0, 1, 1, 0, 0, 0, 0, 0, 16, 0, 0x20, 0, 0}}
	tests := []struct {
		name      string
		in        map[string]string // "path" values "dir", "file" and "key" stand for the test paths
		start     []ace
		protected bool
		checkOnly bool
		want      []ace // the explicit list written, nil for no write
		changed   bool
	}{
		{"add to a folder with no list", map[string]string{"path": "dir", "user": "builder", "rights": "Read", "auditFlags": "Success"},
			nil, false, false, []ace{audit(sidUser, ciOI|flagSuccess, 0x20089)}, true},
		{"already there", map[string]string{"path": "dir", "user": "builder", "rights": "Read", "auditFlags": "Success"},
			[]ace{audit(sidUser, ciOI|flagSuccess, 0x20089), inherited}, false, false, nil, false},
		{"change the audit flags in place", map[string]string{"path": "dir", "user": "builder", "rights": "read", "auditFlags": "Failure,Success"},
			[]ace{audit(sidOther, ciOI|flagSuccess, 1), audit(sidUser, ciOI|flagSuccess, 0x20089)}, false, false,
			[]ace{audit(sidOther, ciOI|flagSuccess, 1), audit(sidUser, ciOI|auditBits, 0x20089)}, true},
		{"change the rights and merge duplicates", map[string]string{"path": "dir", "user": "builder", "rights": "Modify\nDelete", "auditFlags": "Failure"},
			[]ace{audit(sidUser, ciOI|flagSuccess, 1), audit(sidUser, ciOI|flagFailure, 2), audit(sidUser, flagContainer|flagFailure, 2)}, false, false,
			[]ace{audit(sidUser, ciOI|flagFailure, 0x301bf), audit(sidUser, flagContainer|flagFailure, 2)}, true},
		{"inherited entries and raw entries stay out of and in the write", map[string]string{"path": "dir", "user": "S-1-1-0", "rights": "FullControl", "auditFlags": "Success,Failure"},
			[]ace{raw, inherited}, true, false, []ace{raw, audit("S-1-1-0", ciOI|auditBits, 0x1f01ff)}, true},
		{"file gets no inheritance", map[string]string{"path": "file", "user": "builder", "rights": "Write", "auditFlags": "Success"},
			nil, false, false, []ace{audit(sidUser, flagSuccess, 0x116)}, true},
		{"file with inheritance None", map[string]string{"path": "file", "user": "builder", "rights": "0x1", "inheritanceFlags": "None", "propagationFlags": "None", "auditFlags": "Success"},
			nil, false, false, []ace{audit(sidUser, flagSuccess, 1)}, true},
		{"registry key", map[string]string{"path": `HKLM:\SOFTWARE\Minzo`, "user": "builder", "rights": "ReadKey,SetValue", "auditFlags": "Success"},
			nil, false, false, []ace{audit(sidUser, flagContainer|flagSuccess, 0x2001b)}, true},
		{"registry key long hive name", map[string]string{"path": `HKEY_LOCAL_MACHINE\SOFTWARE\Minzo`, "user": "builder", "rights": "FullControl", "auditFlags": "Failure"},
			nil, false, false, []ace{audit(sidUser, flagContainer|flagFailure, 0xf003f)}, true},
		{"inherit only, subfolders", map[string]string{"path": "dir", "user": "builder", "rights": "Read", "inheritanceFlags": "ContainerInherit", "propagationFlags": "InheritOnly,NoPropagateInherit", "auditFlags": "Success"},
			nil, false, false, []ace{audit(sidUser, flagContainer|flagInheritOnly|flagNoPropagate|flagSuccess, 0x20089)}, true},
		{"checkOnly writes nothing", map[string]string{"path": "dir", "user": "builder", "rights": "Read", "auditFlags": "Success"},
			nil, false, true, nil, true},
		{"absent removes every explicit entry of the account", map[string]string{"path": "dir", "user": "builder", "state": "absent"},
			[]ace{audit(sidUser, ciOI|flagSuccess, 1), audit(sidOther, ciOI|flagSuccess, 1), audit(sidUser, flagFailure, 2), inherited}, false, false,
			[]ace{audit(sidOther, ciOI|flagSuccess, 1)}, true},
		{"absent with the same inputs as present", map[string]string{"path": "dir", "user": "builder", "rights": "Read", "auditFlags": "Success", "state": "absent"},
			[]ace{audit(sidUser, ciOI|flagSuccess, 0x20089), audit(sidUser, ciOI|flagFailure, 0x20089)}, false, false,
			[]ace{audit(sidUser, ciOI|flagFailure, 0x20089)}, true},
		{"absent with a narrower inheritance matches nothing", map[string]string{"path": "dir", "user": "builder", "inheritanceFlags": "ContainerInherit", "state": "absent"},
			[]ace{audit(sidUser, ciOI|flagSuccess, 1)}, false, false, nil, false},
		{"absent and nothing there", map[string]string{"path": "dir", "user": "builder", "state": "absent"},
			[]ace{inherited}, false, false, nil, false},
		{"absent checkOnly", map[string]string{"path": "dir", "user": "builder", "state": "absent"},
			[]ace{audit(sidUser, ciOI|flagSuccess, 1)}, false, true, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			dir, file := paths(t)
			in := map[string]string{}
			for k, v := range tt.in {
				in[k] = v
			}
			target := map[string]string{"dir": dir, "file": file}[in["path"]]
			if target != "" {
				in["path"] = target
			} else {
				target = key
			}
			setInputs(t, in)
			f := &fakeObjects{lists: map[string]sacl{target: {Protected: tt.protected, Entries: tt.start}}}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f.open); err != nil {
				t.Fatal(err)
			}
			var want []string
			if tt.want != nil {
				want = []string{fmt.Sprintf("set %s %v %v %v", target, target == key, tt.protected, tt.want)}
			}
			if r.Changed != tt.changed || !slices.Equal(f.calls, want) {
				t.Errorf("changed %v calls %v\nwant %v %v\n%s", r.Changed, f.calls, tt.changed, want, out.String())
			}
			if tt.checkOnly && !strings.Contains(out.String(), "Would change the audit entries") {
				t.Errorf("no Would line:\n%s", out.String())
			}
			if !tt.checkOnly {
				f.calls = nil
				r2 := &task.Run{}
				if err := run(r2, f.open); err != nil || r2.Changed || len(f.calls) > 0 {
					t.Errorf("second run: err %v changed %v calls %v", err, r2.Changed, f.calls)
				}
			}
		})
	}
}

func TestErrors(t *testing.T) {
	task.Out = io.Discard
	dir, _ := paths(t)
	setInputs(t, map[string]string{"path": dir, "user": "builder", "rights": "Read", "auditFlags": "Success"})
	f := &fakeObjects{lists: map[string]sacl{dir: {}}, fail: errors.New("refused")}
	r := &task.Run{}
	if err := run(r, f.open); err == nil || !strings.Contains(err.Error(), "refused") || !r.Changed {
		t.Errorf("set error: %v changed %v", err, r.Changed)
	}
	noAdmin := func() (objects, error) { return nil, errors.New("needs an agent running as administrator") }
	if err := run(&task.Run{CheckOnly: true}, noAdmin); err == nil || !strings.Contains(err.Error(), "administrator") {
		t.Errorf("open error: %v", err)
	}
	setInputs(t, map[string]string{"path": `HKLM:\SOFTWARE\Nope`, "user": "builder", "rights": "ReadKey", "auditFlags": "Success"})
	if err := run(&task.Run{}, (&fakeObjects{lists: map[string]sacl{}}).open); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("missing key: %v", err)
	}
}
