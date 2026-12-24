// SPDX-License-Identifier: Apache-2.0

package textfile

import (
	"errors"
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
