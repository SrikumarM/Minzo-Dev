// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// TestRealCompression compresses and uncompresses a folder tree under t.TempDir() only, a read-only file
// included, each step twice: the second run must change nothing.
func TestRealCompression(t *testing.T) {
	task.Out = io.Discard
	dir := filepath.Join(t.TempDir(), "d")
	ro := filepath.Join(dir, "sub", "ro.txt")
	if err := os.MkdirAll(filepath.Dir(ro), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ro, []byte("some text to compress"), 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(ro, 0o644) })
	o := open()
	if err := o.Supported(dir); err != nil {
		t.Skip(err)
	}
	for _, state := range []string{"present", "absent"} {
		setInputs(t, map[string]string{"path": dir, "state": state, "recurse": "true"})
		for i, wantChanged := range []bool{true, false} {
			r := &task.Run{}
			if err := run(r, o); err != nil || r.Changed != wantChanged {
				t.Fatalf("%s run %d: changed %v err %v", state, i+1, r.Changed, err)
			}
		}
		for _, p := range []string{dir, ro} {
			if on, err := o.Compressed(p); err != nil || on != (state == "present") {
				t.Errorf("%s: %s compressed %v err %v", state, p, on, err)
			}
		}
		if fi, err := os.Stat(ro); err != nil || fi.Mode().Perm()&0o200 != 0 {
			t.Errorf("%s: the read-only mark of %s was not put back: %v %v", state, ro, fi, err)
		}
	}
}
