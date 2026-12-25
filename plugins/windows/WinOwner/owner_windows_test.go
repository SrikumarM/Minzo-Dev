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

// TestRealOwner makes the agent's own account the owner of a folder tree under t.TempDir() only, twice:
// the second run must change nothing. An elevated agent's new files are owned by Administrators, so the
// first run changes them there.
func TestRealOwner(t *testing.T) {
	task.Out = io.Discard
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	me := tu.User.Sid.String()
	dir := filepath.Join(t.TempDir(), "d")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "f.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	o := open()
	if err := o.Prepare(me); err != nil {
		t.Fatalf("Prepare for the agent's own account: %v", err)
	}
	setInputs(t, map[string]string{"path": dir, "user": me, "recurse": "true"})
	if err := run(&task.Run{}, o); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{dir, filepath.Join(dir, "sub"), filepath.Join(dir, "sub", "f.txt")} {
		if got, err := o.Owner(p); err != nil || got != me {
			t.Errorf("owner of %s is %s (%v), want %s", p, got, err, me)
		}
	}
	again := &task.Run{}
	if err := run(again, o); err != nil || again.Changed {
		t.Errorf("second run changed %v err %v", again.Changed, err)
	}
}
