// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLong(t *testing.T) {
	deep := `C:\` + strings.Repeat(`d\`, 120) + "f.txt"
	for in, want := range map[string]string{`C:\a`: `C:\a`, deep: `\\?\` + deep,
		`\\srv\share\` + deep[3:]: `\\?\UNC\srv\share\` + deep[3:], `\\?\` + deep: `\\?\` + deep} {
		if got := long(in); got != want {
			t.Errorf("long(%q) = %q, want %q", in, got, want)
		}
		if got := short(long(in)); got != strings.TrimPrefix(in, `\\?\`) {
			t.Errorf("short(long(%q)) = %q", in, got)
		}
	}
}

// TestLongPathCopy copies into a folder more than 260 characters deep, made and replaced in t.TempDir.
func TestLongPathCopy(t *testing.T) {
	tmp := tree(t)
	t.Chdir(filepath.Join(tmp, "repo"))
	dest := filepath.Join(tmp, "out", strings.Repeat(`long-folder-name\`, 16)+"app.conf") // over 260 characters, short names
	twice(t, map[string]string{"src": "app.conf", "dest": filepath.Dir(dest) + `\`})
	os.WriteFile(dest, []byte("old"), 0o644)
	twice(t, map[string]string{"src": "app.conf", "dest": dest, "backup": "true"})
	if read(t, dest) != "hello\n" {
		t.Error("long path not replaced")
	}
}
