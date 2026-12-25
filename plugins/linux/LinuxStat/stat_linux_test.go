// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io/fs"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func TestLinuxTypes(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "p"), 0o600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	for name, typ := range map[string]string{"p": "fifo", "s": "socket"} {
		// A checksum is asked for: reading a fifo would block, so it must not be opened.
		got, _, err := try(t, dir, "PATH", name, "CHECKSUM", "sha256")
		if err != nil {
			t.Fatal(name, err)
		}
		want(t, got, "type", typ, "checksum", "")
	}
	got, _, err := try(t, "/", "PATH", "dev/null", "CHECKSUM", "sha256")
	if err != nil {
		t.Fatal(err)
	}
	want(t, got, "type", "device", "checksum", "")
	got, _, err = try(t, "/", "PATH", "")
	if err != nil {
		t.Fatal(err)
	}
	want(t, got, "type", "directory", "uid", "0")
}

func TestOwnerAndMode(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	write(t, p, "x")
	if err := os.Chmod(p, 0o755|fs.ModeSetuid|fs.ModeSticky); err != nil {
		t.Fatal(err)
	}
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	g, err := user.LookupGroupId(strconv.Itoa(os.Getegid()))
	if err != nil {
		t.Skip("no name for my group:", err)
	}
	got, _, err := try(t, dir, "PATH", "f")
	if err != nil {
		t.Fatal(err)
	}
	want(t, got, "mode", "5755", "uid", me.Uid, "owner", me.Username, "gid", strconv.Itoa(os.Getegid()), "group", g.Name)
}

// An owner with no name in /etc/passwd or /etc/group is given as its number.
func TestUnknownOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to give a file to an unknown id")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	write(t, p, "x")
	if err := os.Chown(p, 54321, 54322); err != nil {
		t.Fatal(err)
	}
	got, _, err := try(t, dir, "PATH", "f")
	if err != nil {
		t.Fatal(err)
	}
	want(t, got, "owner", "54321", "uid", "54321", "group", "54322", "gid", "54322")
}

// Attributes and the SELinux label come from the real file system: whatever it keeps, the run works and the
// letters match the names. A fifo is neither opened for its content type nor for its attributes.
func TestAttributesAndSelinux(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "f"), "x")
	got, log, err := try(t, dir, "PATH", "f", "GETATTRIBUTES", "true", "GETSELINUXCONTEXT", "true")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("attrFlags %q attributes %q selinuxContext %q", got["attrFlags"], got["attributes"], got["selinuxContext"])
	if got["attrFlags"] == "" && !strings.Contains(log, "No attributes") {
		t.Errorf("no attributes and no reason in %q", log)
	}
	if n := strings.Count(got["attributes"], ",") + 1; got["attrFlags"] != "" && n != len(got["attrFlags"]) {
		t.Errorf("%d names for %q", n, got["attrFlags"])
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "p"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, _, err = try(t, dir, "PATH", "p", "GETMIME", "true", "GETATTRIBUTES", "true")
	if err != nil {
		t.Fatal(err)
	}
	want(t, got, "mimeType", "inode/fifo", "attrFlags", "")
}
