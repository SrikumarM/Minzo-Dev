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
	sidUser   = "S-1-5-21-1-2-3-1001"
	sidOther  = "S-1-5-21-1-2-3-1002"
	sidAdmins = "S-1-5-32-544"
)

// fakeObjects keeps an owner per path; a path it has not seen is owned by Administrators.
type fakeObjects struct {
	owner      map[string]string
	calls      []string
	prepareErr error
	setErr     error
}

var accounts = map[string]string{"builder": sidUser, `.\builder`: sidUser, `pc\builder`: sidUser, "builder@contoso.com": sidUser,
	"other": sidOther, `builtin\administrators`: sidAdmins}

func (f *fakeObjects) Resolve(a string) (string, string, error) {
	if strings.HasPrefix(strings.ToUpper(a), "S-1-") {
		return strings.ToUpper(a), a, nil
	}
	if sid, ok := accounts[strings.ToLower(a)]; ok {
		return sid, a, nil
	}
	return "", "", fmt.Errorf("the account %s is not found", a)
}

func (f *fakeObjects) Owner(p string) (string, error) {
	if s, ok := f.owner[p]; ok {
		return s, nil
	}
	return sidAdmins, nil
}

func (f *fakeObjects) Prepare(string) error { return f.prepareErr }

func (f *fakeObjects) SetOwner(p, sid string) error {
	f.calls = append(f.calls, "owner "+filepath.Base(p)+" "+sid)
	if f.setErr != nil {
		return f.setErr
	}
	f.owner[p] = sid
	return nil
}

// tree makes app/, app/a.txt, app/sub/ and app/sub/b.txt under a temp folder, all owned by builder.
func tree(t *testing.T) (dir string, f *fakeObjects) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	f = &fakeObjects{owner: map[string]string{dir: sidUser, filepath.Join(dir, "sub"): sidUser}}
	for _, p := range []string{filepath.Join(dir, "a.txt"), filepath.Join(dir, "sub", "b.txt")} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.owner[p] = sidUser
	}
	return dir, f
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	// The agent applies the task.yaml defaults, so the tests send them too.
	if _, ok := in["recurse"]; !ok {
		t.Setenv("INPUT_RECURSE", "false")
	}
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name      string
		user      string
		recurse   string
		before    map[string]string // owners by path below the folder, "" for the folder itself
		checkOnly bool
		calls     []string
	}{
		{"already the owner", "builder", "false", nil, false, nil},
		{"already, by SID", sidUser, "true", nil, false, nil},
		{"already, by UPN", "builder@contoso.com", "false", nil, false, nil},
		{"folder only", "other", "false", nil, false, []string{"owner app " + sidOther}},
		{"recurse", "BUILTIN\\Administrators", "true", nil, false,
			[]string{"owner app " + sidAdmins, "owner a.txt " + sidAdmins, "owner sub " + sidAdmins, "owner b.txt " + sidAdmins}},
		{"recurse changes only what differs", "builder", "true", map[string]string{"a.txt": sidOther, "sub/b.txt": sidAdmins}, false,
			[]string{"owner a.txt " + sidUser, "owner b.txt " + sidUser}},
		{"no recurse leaves the contents", "builder", "false", map[string]string{"a.txt": sidOther}, false, nil},
		{"checkOnly", "other", "true", nil, true, nil},
		{"checkOnly nothing", "builder", "true", nil, true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, f := tree(t)
			for rel, sid := range tt.before {
				f.owner[filepath.Join(dir, rel)] = sid
			}
			setInputs(t, map[string]string{"path": dir, "user": tt.user, "recurse": tt.recurse})
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f); err != nil {
				t.Fatal(err)
			}
			wantChanged := len(tt.calls) > 0 || tt.name == "checkOnly"
			if r.Changed != wantChanged || !slices.Equal(f.calls, tt.calls) {
				t.Errorf("changed %v calls %q, want %v %q", r.Changed, f.calls, wantChanged, tt.calls)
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
	dir, f := tree(t)
	file := filepath.Join(dir, "a.txt")
	setInputs(t, map[string]string{"path": file, "user": "other", "recurse": "true"})
	if err := run(&task.Run{}, f); err != nil || !slices.Equal(f.calls, []string{"owner a.txt " + sidOther}) {
		t.Errorf("calls %v err %v", f.calls, err)
	}
}

func TestRecurseSkipsLinks(t *testing.T) {
	task.Out = io.Discard
	dir, f := tree(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	f.owner[filepath.Join(dir, "link")] = sidOther
	setInputs(t, map[string]string{"path": dir, "user": "builder", "recurse": "true"})
	if err := run(&task.Run{}, f); err != nil || len(f.calls) > 0 {
		t.Errorf("calls %v err %v", f.calls, err)
	}
}

func TestPrivilegeMissing(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	dir, f := tree(t)
	f.prepareErr = errors.New("needs SeRestorePrivilege")
	setInputs(t, map[string]string{"path": dir, "user": "other", "recurse": "true"})
	r := &task.Run{}
	if err := run(r, f); err == nil || !strings.Contains(err.Error(), "SeRestorePrivilege") || r.Changed || len(f.calls) > 0 {
		t.Errorf("real run: err %v changed %v calls %v", err, r.Changed, f.calls)
	}
	r = &task.Run{CheckOnly: true}
	if err := run(r, f); err != nil || !r.Changed || len(f.calls) > 0 || !strings.Contains(out.String(), "A real run would fail") {
		t.Errorf("checkOnly: err %v changed %v calls %v log %s", err, r.Changed, f.calls, out.String())
	}
}

func TestSetOwnerFails(t *testing.T) {
	task.Out = io.Discard
	dir, f := tree(t)
	f.setErr = errors.New("access is denied")
	setInputs(t, map[string]string{"path": dir, "user": "other", "recurse": "true"})
	r := &task.Run{}
	if err := run(r, f); err == nil || !strings.Contains(err.Error(), "access is denied") || !r.Changed || len(f.calls) != 1 {
		t.Errorf("err %v changed %v calls %v", err, r.Changed, f.calls)
	}
}

func TestDescribe(t *testing.T) {
	if got := describe([]string{"a"}); got != "a" {
		t.Error(got)
	}
	if got := describe([]string{"a", "b", "c", "d", "e", "f", "g"}); got != "7 items: a, b, c, d, e and 2 more" {
		t.Error(got)
	}
}
