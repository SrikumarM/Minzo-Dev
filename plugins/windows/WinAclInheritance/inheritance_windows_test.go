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

// TestRealInheritance turns inheritance off and on again on a folder under t.TempDir() only, each step
// twice: the second run must change nothing.
func TestRealInheritance(t *testing.T) {
	task.Out = io.Discard
	dir := filepath.Join(t.TempDir(), "d")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	o := open()
	// Registered after TempDir, so it runs first: the folder must stay removable.
	t.Cleanup(func() { o.SetDACL(dir, nil, false) })
	start, err := o.Get(dir)
	if err != nil {
		t.Fatal(err)
	}
	if start.Protected || len(explicitOf(start)) > 0 {
		t.Skipf("the temp folder does not plainly inherit: %+v", start)
	}

	setInputs(t, map[string]string{"path": dir, "state": "absent", "reorganize": "true"})
	for i, wantChanged := range []bool{true, false} {
		r := &task.Run{}
		if err := run(r, o); err != nil || r.Changed != wantChanged {
			t.Fatalf("off run %d: changed %v err %v", i+1, r.Changed, err)
		}
	}
	off, err := o.Get(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !off.Protected || len(explicitOf(off)) != len(start.Entries) {
		t.Errorf("after off: %+v, want protected with the %d entries it inherited", off, len(start.Entries))
	}

	setInputs(t, map[string]string{"path": dir, "state": "present", "reorganize": "true"})
	for i, wantChanged := range []bool{true, false} {
		r := &task.Run{}
		if err := run(r, o); err != nil || r.Changed != wantChanged {
			t.Fatalf("on run %d: changed %v err %v", i+1, r.Changed, err)
		}
	}
	on, err := o.Get(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Generic rights or CREATOR OWNER entries come back changed, so only the plain ones must be gone.
	if on.Protected || len(explicitOf(on)) >= len(start.Entries) {
		t.Errorf("after on: %+v, want inheriting with the copied entries removed", on)
	}
}
