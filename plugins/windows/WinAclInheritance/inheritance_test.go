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
	sidAdmins = "S-1-5-32-544"
	sidSystem = "S-1-5-18"
	oici      = 0x03 // object and container inherit
)

// fakeObjects keeps one security per path and acts as Windows does on a write: the parent's entries
// come back unless the list is protected.
type fakeObjects struct {
	sec   map[string]security
	calls []string
	fail  error
}

func (f *fakeObjects) Get(p string) (security, error) {
	s, ok := f.sec[p]
	if !ok {
		return security{}, errors.New("read the access list of " + p + ": not found")
	}
	s.Entries = append([]ace(nil), s.Entries...)
	return s, nil
}

func (f *fakeObjects) SetDACL(p string, explicit []ace, protected bool) error {
	f.calls = append(f.calls, fmt.Sprintf("dacl %v %v", protected, explicit))
	if f.fail != nil {
		return f.fail
	}
	entries := append([]ace(nil), explicit...)
	if !protected {
		entries = append(entries, parentEntries...)
	}
	f.sec[p] = security{Protected: protected, Entries: entries}
	return nil
}

// parentEntries are what the folder inherits.
var parentEntries = []ace{
	{Type: 0, Flags: flagInherited | oici, Mask: 0x1F01FF, SID: sidSystem},
	{Type: 0, Flags: flagInherited | oici, Mask: 0x1F01FF, SID: sidAdmins},
}

var (
	userRX    = ace{Type: 0, Flags: oici, Mask: 0x1200A9, SID: sidUser}
	systemDup = ace{Type: 0, Flags: oici, Mask: 0x1F01FF, SID: sidSystem}
	adminsDup = ace{Type: 0, Flags: oici, Mask: 0x1F01FF, SID: sidAdmins}
)

func folder(t *testing.T, s security) (string, *fakeObjects) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "app")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, &fakeObjects{sec: map[string]security{dir: s}}
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	// The agent applies the task.yaml defaults, so the tests send them too.
	for k, v := range map[string]string{"state": "absent", "reorganize": "false"} {
		if _, ok := in[k]; !ok {
			t.Setenv("INPUT_"+task.EnvName(k), v)
		}
	}
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
}

func explicitOf(s security) []ace {
	var out []ace
	for _, e := range s.Entries {
		if !e.inherited() {
			out = append(out, e)
		}
	}
	return out
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	inheriting := func(explicit ...ace) security { return security{Entries: append(explicit, parentEntries...)} }
	tests := []struct {
		name       string
		before     security
		state      string
		reorganize string
		checkOnly  bool
		calls      int
		want       []ace // explicit entries after
		wantProt   bool
	}{
		{"already off", security{Protected: true, Entries: []ace{userRX}}, "absent", "true", false, 0, []ace{userRX}, true},
		{"already on", inheriting(userRX), "present", "true", false, 0, []ace{userRX}, false},
		{"off, remove inherited", inheriting(userRX), "absent", "false", false, 1, []ace{userRX}, true},
		{"off, copy inherited", inheriting(userRX), "absent", "true", false, 1, []ace{userRX, systemDup, adminsDup}, true},
		{"on, keep own entries", security{Protected: true, Entries: []ace{userRX, systemDup}}, "present", "false", false, 1, []ace{userRX, systemDup}, false},
		{"on, remove repeats", security{Protected: true, Entries: []ace{userRX, systemDup, adminsDup}}, "present", "true", false, 2, []ace{userRX}, false},
		{"on, nothing repeats", security{Protected: true, Entries: []ace{userRX}}, "present", "true", false, 1, []ace{userRX}, false},
		{"on, other flags are no repeat", security{Protected: true, Entries: []ace{{Type: 0, Mask: 0x1F01FF, SID: sidSystem}}}, "present", "true", false, 1,
			[]ace{{Type: 0, Mask: 0x1F01FF, SID: sidSystem}}, false},
		{"checkOnly off", inheriting(userRX), "absent", "true", true, 0, []ace{userRX}, false},
		{"checkOnly on", security{Protected: true, Entries: []ace{userRX, systemDup}}, "present", "true", true, 0, []ace{userRX, systemDup}, true},
		{"checkOnly nothing", inheriting(userRX), "present", "false", true, 0, []ace{userRX}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, f := folder(t, tt.before)
			setInputs(t, map[string]string{"path": dir, "state": tt.state, "reorganize": tt.reorganize})
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f); err != nil {
				t.Fatal(err)
			}
			wantChanged := tt.calls > 0 || tt.checkOnly && tt.name != "checkOnly nothing"
			if r.Changed != wantChanged || len(f.calls) != tt.calls {
				t.Errorf("changed %v calls %q, want %v and %d calls", r.Changed, f.calls, wantChanged, tt.calls)
			}
			got := f.sec[dir]
			if fmt.Sprint(explicitOf(got)) != fmt.Sprint(tt.want) || got.Protected != tt.wantProt {
				t.Errorf("explicit %v protected %v, want %v %v", explicitOf(got), got.Protected, tt.want, tt.wantProt)
			}
			if tt.checkOnly {
				return
			}
			f.calls = nil
			again := &task.Run{}
			if err := run(again, f); err != nil || again.Changed || len(f.calls) > 0 {
				t.Errorf("second run changed %v calls %v err %v", again.Changed, f.calls, err)
			}
		})
	}
}

func TestFile(t *testing.T) {
	task.Out = io.Discard
	file := filepath.Join(t.TempDir(), "app.conf")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &fakeObjects{sec: map[string]security{file: {Entries: []ace{{Type: 0, Flags: flagInherited, Mask: 0x1F01FF, SID: sidSystem}}}}}
	setInputs(t, map[string]string{"path": file, "reorganize": "true"})
	if err := run(&task.Run{}, f); err != nil {
		t.Fatal(err)
	}
	if got := f.sec[file]; !got.Protected || fmt.Sprint(got.Entries) != fmt.Sprint([]ace{{Type: 0, Mask: 0x1F01FF, SID: sidSystem}}) {
		t.Errorf("got %+v", got)
	}
}

func TestRawEntryCopied(t *testing.T) {
	task.Out = io.Discard
	raw := ace{Type: 5, Flags: flagInherited | oici, Raw: []byte{5, flagInherited | oici, 8, 0, 1, 2, 3, 4}}
	dir, f := folder(t, security{Entries: []ace{raw}})
	setInputs(t, map[string]string{"path": dir, "reorganize": "true"})
	if err := run(&task.Run{}, f); err != nil {
		t.Fatal(err)
	}
	got := f.sec[dir].Entries
	if len(got) != 1 || got[0].Flags != oici || got[0].Raw == nil {
		t.Errorf("got %+v", got)
	}
}

// TestEmptyListRefused: turning inheritance off must not leave an access list with no entries, in a
// real run or a check-only one.
func TestEmptyListRefused(t *testing.T) {
	task.Out = io.Discard
	for _, tt := range []struct {
		name, reorganize string
		before           security
		want             string
	}{
		{"defaults", "false", security{Entries: parentEntries}, "set reorganize=true to keep the 2 inherited"},
		{"nothing to keep", "true", security{}, "inherits no entries to keep"},
	} {
		for _, checkOnly := range []bool{false, true} {
			dir, f := folder(t, tt.before)
			setInputs(t, map[string]string{"path": dir, "reorganize": tt.reorganize})
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, f)
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), "reorganize="+tt.reorganize) ||
				r.Changed || len(f.calls) > 0 || f.sec[dir].Protected {
				t.Errorf("%s checkOnly %v: err %v changed %v calls %v", tt.name, checkOnly, err, r.Changed, f.calls)
			}
		}
	}
}

func TestErrors(t *testing.T) {
	task.Out = io.Discard
	dir, f := folder(t, security{NullDACL: true})
	setInputs(t, map[string]string{"path": dir})
	if err := run(&task.Run{}, f); err == nil || !strings.Contains(err.Error(), "no access list") || len(f.calls) > 0 {
		t.Errorf("null list: err %v calls %v", err, f.calls)
	}
	dir, f = folder(t, security{Entries: append([]ace{userRX}, parentEntries...)})
	f.fail = errors.New("access is denied")
	setInputs(t, map[string]string{"path": dir})
	r := &task.Run{}
	if err := run(r, f); err == nil || !strings.Contains(err.Error(), "access is denied") || !r.Changed {
		t.Errorf("write fails: err %v changed %v", err, r.Changed)
	}
	f = &fakeObjects{sec: map[string]security{}}
	if err := run(&task.Run{}, f); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("read fails: err %v", err)
	}
}

func TestDedupe(t *testing.T) {
	deny := ace{Type: 1, Flags: oici, Mask: 0x1F01FF, SID: sidSystem}
	kept, n := dedupe(append([]ace{systemDup, deny, userRX}, parentEntries...))
	if n != 1 || fmt.Sprint(kept) != fmt.Sprint([]ace{deny, userRX}) {
		t.Errorf("kept %v n %d", kept, n)
	}
}
