// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

// These run the real Windows calls, inside a temporary folder only.

func TestWinAttrs(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "f.txt")
	os.WriteFile(f, []byte("x"), 0o644)
	for _, p := range []string{f, dir} {
		for _, want := range [][2]bool{{true, true}, {false, true}, {true, false}, {false, false}} {
			if err := (winAttrs{}).Set(p, want[0], want[1]); err != nil {
				t.Fatal(err)
			}
			if ro, hid, err := (winAttrs{}).Get(p); err != nil || [2]bool{ro, hid} != want {
				t.Errorf("%s: got %v %v %v, want %v", p, ro, hid, err, want)
			}
		}
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Errorf("the folder is no longer a folder: %v", err)
	}
}

func TestRemoveReadOnlyTree(t *testing.T) {
	p := setup(t, map[string]string{"PATH": "d", "STATE": "absent"})
	sub, g := filepath.Join(p, "sub"), filepath.Join(p, "sub", "g.txt")
	for _, x := range []string{g, sub} {
		if err := (winAttrs{}).Set(x, true, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := run(&task.Run{}, winAttrs{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Errorf("the folder is still there: %v", err)
	}
}

func TestTouchReadOnly(t *testing.T) {
	p := setup(t, map[string]string{"PATH": "f.txt", "STATE": "touch"})
	old := time.Now().Add(-time.Hour)
	os.Chtimes(p, old, old)
	(winAttrs{}).Set(p, true, false)
	defer (winAttrs{}).Set(p, false, false)
	if err := run(&task.Run{}, winAttrs{}); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(p)
	if ro, _, _ := (winAttrs{}).Get(p); !ro || time.Since(fi.ModTime()) > time.Minute {
		t.Errorf("read-only %v, time %s", ro, fi.ModTime())
	}
}

func TestIsRoot(t *testing.T) {
	for p, want := range map[string]bool{`C:\`: true, `C:`: true, `\`: true, `.`: true, `C:\x\..`: true, `\\srv\share\`: true,
		`C:\x`: false, `x`: false, `..`: false, `C:\x\..\y`: false} {
		if got := isRoot(p); got != want {
			t.Errorf("isRoot(%q) = %v, want %v", p, got, want)
		}
	}
}
