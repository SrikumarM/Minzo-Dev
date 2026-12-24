// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fakeAttrs keeps the attributes in memory: [read-only, hidden] per path.
type fakeAttrs map[string][2]bool

func (f fakeAttrs) Get(p string) (bool, bool, error) {
	if _, err := os.Stat(p); err != nil {
		return false, false, err
	}
	return f[p][0], f[p][1], nil
}
func (f fakeAttrs) Set(p string, ro, hid bool) error { f[p] = [2]bool{ro, hid}; return nil }

func setup(t *testing.T, inputs map[string]string) string {
	task.Out = io.Discard
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "f.txt"), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(dir, "d", "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "d", "sub", "g.txt"), []byte("y"), 0o644)
	for k, v := range inputs {
		if k == "PATH" {
			v = filepath.Join(dir, v)
		}
		t.Setenv("INPUT_"+k, v)
	}
	return filepath.Join(dir, inputs["PATH"])
}

func TestRun(t *testing.T) {
	tests := []struct {
		name    string
		inputs  map[string]string
		changed bool
		exists  bool
		attrs   [2]bool
	}{
		{"file kept", map[string]string{"PATH": "f.txt"}, false, true, [2]bool{}},
		{"file set read-only", map[string]string{"PATH": "f.txt", "READONLY": "true"}, true, true, [2]bool{true, false}},
		{"file set hidden, clear read-only", map[string]string{"PATH": "f.txt", "HIDDEN": "true", "READONLY": "false"}, true, true, [2]bool{false, true}},
		{"folder kept", map[string]string{"PATH": "d", "STATE": "directory"}, false, true, [2]bool{}},
		{"folder created with parents", map[string]string{"PATH": `new\a\b`, "STATE": "directory", "HIDDEN": "true"}, true, true, [2]bool{false, true}},
		{"folder removed", map[string]string{"PATH": "d", "STATE": "absent"}, true, false, [2]bool{}},
		{"file removed", map[string]string{"PATH": "f.txt", "STATE": "absent"}, true, false, [2]bool{}},
		{"absent kept", map[string]string{"PATH": "nope", "STATE": "absent"}, false, false, [2]bool{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := setup(t, tt.inputs)
			_, before := os.Stat(p)
			fa := fakeAttrs{}
			r := &task.Run{CheckOnly: true}
			if err := run(r, fa); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(p); (err == nil) != (before == nil) || r.Changed != tt.changed || len(fa) != 0 {
				t.Fatalf("checkOnly changed the path or attributes %v, changed %v", fa, r.Changed)
			}
			r = &task.Run{}
			if err := run(r, fa); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(p); (err == nil) != tt.exists || r.Changed != tt.changed || fa[p] != tt.attrs {
				t.Errorf("exists %v changed %v attrs %v, want %v %v %v", err == nil, r.Changed, fa[p], tt.exists, tt.changed, tt.attrs)
			}
			r = &task.Run{}
			if err := run(r, fa); err != nil || r.Changed {
				t.Errorf("second run changed %v, %v", r.Changed, err)
			}
		})
	}
}

func TestTouch(t *testing.T) {
	p := setup(t, map[string]string{"PATH": "t.txt", "STATE": "touch", "READONLY": "true"})
	fa := fakeAttrs{}
	r := &task.Run{CheckOnly: true}
	if err := run(r, fa); err != nil || !r.Changed {
		t.Fatalf("checkOnly: changed %v, %v", r.Changed, err)
	}
	if _, err := os.Stat(p); err == nil {
		t.Fatal("checkOnly created the file")
	}
	for i := range 2 {
		r = &task.Run{}
		if err := run(r, fa); err != nil || !r.Changed {
			t.Fatalf("run %d: changed %v, %v", i, r.Changed, err)
		}
	}
	if fi, err := os.Stat(p); err != nil || fi.Size() != 0 || fa[p] != [2]bool{true, false} {
		t.Errorf("touched file %v, %v, attrs %v", fi, err, fa[p])
	}
}

func TestRunErrors(t *testing.T) {
	tests := []struct {
		name   string
		inputs map[string]string
		want   string
	}{
		{"path required", map[string]string{}, "path is required"},
		{"file missing", map[string]string{"PATH": "nope"}, "does not exist"},
		{"file is a folder", map[string]string{"PATH": "d"}, "is a folder"},
		{"folder is a file", map[string]string{"PATH": "f.txt", "STATE": "directory"}, "is not a folder"},
		{"attributes with absent", map[string]string{"PATH": "f.txt", "STATE": "absent", "HIDDEN": "true"}, "do not apply"},
		{"bad state", map[string]string{"PATH": "f.txt", "STATE": "link"}, "not one of"},
		{"bad boolean", map[string]string{"PATH": "f.txt", "READONLY": "yes"}, "not true or false"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t, tt.inputs)
			if err := run(&task.Run{}, fakeAttrs{}); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err %v, want %q", err, tt.want)
			}
		})
	}
}
