// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// These call the real Windows reads only: files under the system folder are read, never changed, and the
// only files written are in a temporary folder.

func TestRealExecutable(t *testing.T) {
	notepad := filepath.Join(os.Getenv("SystemRoot"), "System32", "notepad.exe")
	e, err := (winSystem{}).Lstat(notepad)
	if err != nil {
		t.Skipf("no notepad.exe: %v", err)
	}
	if isDir(e) || e.Size == 0 || e.Created.IsZero() || e.ModTime.IsZero() {
		t.Errorf("notepad.exe: %+v", e)
	}
	file, product, err := (winSystem{}).Version(notepad)
	if err != nil || strings.Count(file, ".") != 3 || strings.Count(product, ".") != 3 || strings.HasPrefix(file, "0.") {
		t.Errorf("notepad.exe versions %q %q %v", file, product, err)
	}
	owner, err := (winSystem{}).Owner(notepad)
	if err != nil || !strings.EqualFold(owner, `NT SERVICE\TrustedInstaller`) {
		t.Errorf("notepad.exe owner %q %v", owner, err)
	}
}

func TestRealTempFileAndFolder(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "hello.txt")
	if err := os.WriteFile(p, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	e, err := (winSystem{}).Lstat(p)
	if err != nil || e.Size != 5 || isDir(e) || e.Created.IsZero() {
		t.Fatalf("temp file %+v %v", e, err)
	}
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	// A file an administrator creates may be owned by the Administrators group instead of the user.
	if owner, err := (winSystem{}).Owner(p); err != nil || !strings.EqualFold(owner, me.Username) && !strings.EqualFold(owner, `BUILTIN\Administrators`) {
		t.Errorf("owner %q %v, want %q", owner, err, me.Username)
	}
	if file, product, err := (winSystem{}).Version(p); err != nil || file != "" || product != "" {
		t.Errorf("a text file's version %q %q %v", file, product, err)
	}
	rc, err := (winSystem{}).Open(p)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "hello" {
		t.Errorf("read %q", b)
	}
	if d, err := (winSystem{}).Lstat(dir); err != nil || !isDir(d) || d.Attrs&attrDirectory == 0 {
		t.Errorf("temp folder %+v %v", d, err)
	}
	if owner, err := (winSystem{}).Owner(dir); err != nil || owner == "" {
		t.Errorf("folder owner %q %v", owner, err)
	}
	if _, err := (winSystem{}).Lstat(filepath.Join(dir, "missing", "x.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing path: %v", err)
	}
	if _, err := (winSystem{}).Lstat(filepath.Join(dir, "missing.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing file: %v", err)
	}
}

func TestRealLinks(t *testing.T) {
	// Windows usually ships C:\Documents and Settings as a junction to C:\Users; it is only read, and only
	// checked when it is a reparse point on this machine.
	junction := filepath.VolumeName(os.Getenv("SystemRoot")) + `\Documents and Settings`
	if e, err := (winSystem{}).Lstat(junction); err == nil && e.Attrs&attrReparse != 0 {
		if e.Mode&fs.ModeIrregular == 0 {
			t.Errorf("the junction %s: mode %v attrs %#x", junction, e.Mode, e.Attrs)
		}
		if target, err := (winSystem{}).Readlink(junction); err != nil || !strings.HasSuffix(strings.ToLower(target), `\users`) {
			t.Errorf("the junction's target %q %v", target, err)
		}
		if owner, err := (winSystem{}).Owner(junction); err != nil || owner == "" {
			t.Errorf("the junction's owner %q %v", owner, err)
		}
	}

	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	os.WriteFile(target, []byte("x"), 0o644)
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(target, link); errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) {
		t.Skip("creating a symlink needs developer mode or an administrator")
	} else if err != nil {
		t.Fatal(err)
	}
	if e, err := (winSystem{}).Lstat(link); err != nil || e.Mode&fs.ModeSymlink == 0 {
		t.Errorf("symlink %+v %v", e, err)
	}
	if got, err := (winSystem{}).Readlink(link); err != nil || got != target {
		t.Errorf("symlink target %q %v", got, err)
	}
	if e, err := (winSystem{}).Stat(link); err != nil || e.Size != 1 {
		t.Errorf("through the symlink %+v %v", e, err)
	}
	os.Remove(target)
	if owner, err := (winSystem{}).Owner(link); err != nil || owner == "" {
		t.Errorf("a dangling symlink's owner %q %v", owner, err)
	}
}
