// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fakeFiles keeps the compressed paths; reads are free, SetCompressed is the changing call.
type fakeFiles struct {
	on          map[string]bool
	calls       []string
	unsupported error
	setErr      error
}

func (f *fakeFiles) Supported(string) error { return f.unsupported }

func (f *fakeFiles) Compressed(p string) (bool, error) { return f.on[p], nil }

func (f *fakeFiles) SetCompressed(p string, on bool) error {
	f.calls = append(f.calls, map[bool]string{true: "+", false: "-"}[on]+filepath.Base(p))
	if f.setErr != nil {
		return f.setErr
	}
	f.on[p] = on
	return nil
}

// tree makes app/, app/a.txt, app/sub/ and app/sub/b.txt under a temp folder, none compressed.
func tree(t *testing.T) (string, *fakeFiles) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(dir, "a.txt"), filepath.Join(dir, "sub", "b.txt")} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir, &fakeFiles{on: map[string]bool{}}
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	// The agent applies the task.yaml defaults, so the tests send them too.
	for k, v := range map[string]string{"state": "present", "recurse": "false", "force": "true"} {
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
	all := []string{"", "a.txt", "sub", "sub/b.txt"}
	tests := []struct {
		name      string
		before    []string // compressed paths below the folder, "" for the folder itself
		inputs    map[string]string
		checkOnly bool
		calls     []string
	}{
		{"compress the folder only", nil, nil, false, []string{"+app"}},
		{"already compressed", []string{""}, nil, false, nil},
		{"recurse", nil, map[string]string{"recurse": "true"}, false, []string{"+app", "+a.txt", "+sub", "+b.txt"}},
		{"recurse fixes what differs", []string{"", "sub"}, map[string]string{"recurse": "true"}, false, []string{"+a.txt", "+b.txt"}},
		{"no force stops at a matching folder", []string{""}, map[string]string{"recurse": "true", "force": "false"}, false, nil},
		{"no force still walks a folder that differs", []string{"a.txt"}, map[string]string{"recurse": "true", "force": "false"}, false,
			[]string{"+app", "+sub", "+b.txt"}},
		{"force empty means true", []string{""}, map[string]string{"recurse": "true", "force": ""}, false, []string{"+a.txt", "+sub", "+b.txt"}},
		{"force without recurse does nothing more", []string{""}, map[string]string{"force": "true"}, false, nil},
		{"uncompress", all, map[string]string{"state": "absent", "recurse": "true"}, false, []string{"-app", "-a.txt", "-sub", "-b.txt"}},
		{"already uncompressed", nil, map[string]string{"state": "absent", "recurse": "true"}, false, nil},
		{"state empty means present", nil, map[string]string{"state": ""}, false, []string{"+app"}},
		{"checkOnly", nil, map[string]string{"recurse": "true"}, true, nil},
		{"checkOnly nothing", all, map[string]string{"recurse": "true"}, true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, f := tree(t)
			for _, rel := range tt.before {
				f.on[filepath.Join(dir, rel)] = true
			}
			in := map[string]string{"path": dir}
			for k, v := range tt.inputs {
				in[k] = v
			}
			setInputs(t, in)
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
	setInputs(t, map[string]string{"path": filepath.Join(dir, "a.txt"), "recurse": "true"})
	if err := run(&task.Run{}, f); err != nil || !slices.Equal(f.calls, []string{"+a.txt"}) {
		t.Errorf("calls %v err %v", f.calls, err)
	}
}

func TestRecurseSkipsLinks(t *testing.T) {
	task.Out = io.Discard
	dir, f := tree(t)
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "link")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	for _, rel := range []string{"", "a.txt", "sub", "sub/b.txt"} {
		f.on[filepath.Join(dir, rel)] = true
	}
	setInputs(t, map[string]string{"path": dir, "recurse": "true"})
	if err := run(&task.Run{}, f); err != nil || len(f.calls) > 0 {
		t.Errorf("calls %v err %v", f.calls, err)
	}
}

func TestErrors(t *testing.T) {
	task.Out = io.Discard
	dir, f := tree(t)
	f.unsupported = errors.New("the volume D:\\ holding x is FAT32, which cannot compress files")
	setInputs(t, map[string]string{"path": dir})
	for _, checkOnly := range []bool{false, true} {
		r := &task.Run{CheckOnly: checkOnly}
		if err := run(r, f); err == nil || !strings.Contains(err.Error(), "cannot compress") || r.Changed || len(f.calls) > 0 {
			t.Errorf("unsupported, checkOnly %v: err %v changed %v calls %v", checkOnly, err, r.Changed, f.calls)
		}
	}
	dir, f = tree(t)
	f.setErr = errors.New("access is denied")
	setInputs(t, map[string]string{"path": dir, "recurse": "true"})
	r := &task.Run{}
	if err := run(r, f); err == nil || !strings.Contains(err.Error(), "access is denied") || !r.Changed || len(f.calls) != 1 {
		t.Errorf("write fails: err %v changed %v calls %v", err, r.Changed, f.calls)
	}
}
