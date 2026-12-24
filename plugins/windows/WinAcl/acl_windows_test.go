// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
	"minzo.dev/plugins/internal/task"
)

// TestRealACL changes the access of a folder and a file under t.TempDir() only, for the current
// user's SID, and puts inheritance back before the temp folder is removed.
func TestRealACL(t *testing.T) {
	task.Out = io.Discard
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	me := tu.User.Sid.String()
	tmp := t.TempDir()
	dir, file := filepath.Join(tmp, "d"), filepath.Join(tmp, "f.txt")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	o := open()
	// Registered after TempDir, so it runs first: a protected list or a deny entry could keep the folder from being removed.
	t.Cleanup(func() {
		for _, p := range []string{file, dir} {
			if err := o.SetDACL(p, nil, false); err != nil {
				t.Error(err)
			}
		}
	})
	start, err := o.Get(dir)
	if err != nil {
		t.Fatal(err)
	}

	steps := []struct {
		name   string
		inputs map[string]string
		check  func(s security) bool
	}{
		{"allow read and execute", map[string]string{"user": me, "rights": "ReadAndExecute"}, func(s security) bool {
			e := explicitOnly(s)
			return len(e) == 1 && e[0].Mask == 0x1200A9 && e[0].Flags == flagObject|flagContainer && e[0].SID == me
		}},
		{"set modify in the same entry", map[string]string{"user": me, "rights": "Modify"}, func(s security) bool {
			e := explicitOnly(s)
			return len(e) == 1 && e[0].Mask == 0x1301BF
		}},
		{"deny write first", map[string]string{"user": me, "rights": "Write", "type": "deny", "inherit": "none"}, func(s security) bool {
			e := explicitOnly(s)
			return len(e) == 2 && e[0].Type == typeDeny && e[0].Mask == 0x116 && e[0].Flags == 0
		}},
		{"remove the deny", map[string]string{"user": me, "type": "deny", "state": "absent"}, func(s security) bool {
			return len(explicitOnly(s)) == 1
		}},
		{"disable inheritance and copy", map[string]string{"inheritance": "disableCopy"}, func(s security) bool {
			return s.Protected && len(explicitOnly(s)) == len(s.Entries) && len(s.Entries) > 1
		}},
		{"enable inheritance", map[string]string{"inheritance": "enable"}, func(s security) bool { return !s.Protected }},
		{"disable inheritance and remove", map[string]string{"inheritance": "disableRemove", "user": me, "rights": "FullControl"}, func(s security) bool {
			return s.Protected && len(s.Entries) > 0 && len(explicitOnly(s)) == len(s.Entries)
		}},
		{"enable again", map[string]string{"inheritance": "enable"}, func(s security) bool { return !s.Protected }},
		{"owner kept", map[string]string{"owner": start.Owner}, func(s security) bool { return s.Owner == start.Owner }},
	}
	for _, st := range steps {
		t.Run(st.name, func(t *testing.T) {
			setInputs(t, map[string]string{"path": dir})
			setInputs(t, st.inputs)
			wants := []bool{true, false}
			if st.name == "owner kept" {
				wants = []bool{false}
			}
			for i, want := range wants {
				check := &task.Run{CheckOnly: true}
				if err := run(check, o); err != nil || check.Changed != want {
					t.Errorf("run %d checkOnly: changed %v err %v, want %v", i+1, check.Changed, err, want)
				}
				r := &task.Run{}
				if err := run(r, o); err != nil {
					t.Fatal(err)
				}
				if r.Changed != want {
					t.Errorf("run %d changed %v, want %v", i+1, r.Changed, want)
				}
			}
			s, err := o.Get(dir)
			if err != nil || !st.check(s) {
				t.Errorf("read back %+v err %v", s, err)
			}
		})
	}

	t.Run("file", func(t *testing.T) {
		setInputs(t, map[string]string{"path": file, "user": me, "rights": "Read"})
		for i, want := range []bool{true, false} {
			r := &task.Run{}
			if err := run(r, o); err != nil || r.Changed != want {
				t.Errorf("run %d changed %v err %v, want %v", i+1, r.Changed, err, want)
			}
		}
	})
}

func TestResolve(t *testing.T) {
	o := open()
	for in, want := range map[string]string{`BUILTIN\Administrators`: "S-1-5-32-544", "S-1-5-32-545": "S-1-5-32-545", `NT AUTHORITY\SYSTEM`: "S-1-5-18"} {
		if sid, _, err := o.Resolve(in); err != nil || sid != want {
			t.Errorf("Resolve(%q) = %s %v, want %s", in, sid, err, want)
		}
	}
	for _, in := range []string{"MinzoNoSuchAccount", "S-1-x"} {
		if _, _, err := o.Resolve(in); err == nil {
			t.Errorf("Resolve(%q) found an account", in)
		}
	}
}

func explicitOnly(s security) []ace {
	var out []ace
	for _, e := range s.Entries {
		if !e.inherited() {
			out = append(out, e)
		}
	}
	return out
}
