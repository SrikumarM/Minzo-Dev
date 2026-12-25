// SPDX-License-Identifier: Apache-2.0

package textfile

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestWriteKeepsXattrs(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	os.WriteFile(p, []byte("a\n"), 0o640)
	err := unix.Setxattr(p, "user.minzo", []byte("kept"), 0)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EPERM) {
		t.Skip("no user extended attributes here:", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(p, []byte("b\n")); err != nil {
		t.Fatal(err)
	}
	bak, err := Backup(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{p, bak} {
		v := make([]byte, 16)
		n, err := unix.Getxattr(f, "user.minzo", v)
		if err != nil || string(v[:n]) != "kept" {
			t.Errorf("%s: user.minzo = %q, %v", f, v[:max(n, 0)], err)
		}
	}
}

// A read-only file with a user.* attribute: the attribute must be set before the temporary file is made
// read-only, or an agent that is not root cannot set it.
func TestWriteReadOnlyKeepsXattr(t *testing.T) {
	p := filepath.Join(t.TempDir(), "ro")
	os.WriteFile(p, []byte("a\n"), 0o644)
	err := unix.Setxattr(p, "user.minzo", []byte("kept"), 0)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EPERM) {
		t.Skip("no user extended attributes here:", err)
	}
	os.Chmod(p, 0o444)
	if err := Write(p, []byte("b\n")); err != nil {
		t.Fatal(err)
	}
	v := make([]byte, 16)
	if n, err := unix.Getxattr(p, "user.minzo", v); err != nil || string(v[:n]) != "kept" {
		t.Errorf("user.minzo = %q, %v", v[:max(n, 0)], err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o444 {
		t.Errorf("mode %v", fi.Mode())
	}
}

// The permissions are on the temporary file before its content goes in, not after.
func TestWriteSecuresBeforeContent(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	os.WriteFile(p, []byte("a\n"), 0o600)
	err := unix.Setxattr(p, "user.minzo", []byte("kept"), 0)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EPERM) {
		t.Skip("no user extended attributes here:", err)
	}
	checked := false
	src := io.MultiReader(readerFunc(func([]byte) (int, error) {
		checked = true
		m, _ := filepath.Glob(filepath.Join(dir, ".f.*.tmp"))
		v := make([]byte, 16)
		if len(m) != 1 {
			t.Errorf("temporary files %v", m)
		} else if n, err := unix.Getxattr(m[0], "user.minzo", v); err != nil || string(v[:n]) != "kept" {
			t.Errorf("while written the temporary file had user.minzo %q, %v", v[:max(n, 0)], err)
		}
		return 0, io.EOF
	}), bytes.NewReader([]byte("b\n")))
	if err := WriteFrom(p, src); err != nil || !checked {
		t.Fatal(err, checked)
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(b []byte) (int, error) { return f(b) }
