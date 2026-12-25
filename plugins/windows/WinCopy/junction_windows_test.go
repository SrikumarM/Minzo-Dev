// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestJunctionKept: with localFollow false a junction is made again as a link, not copied as the folder it
// points to; Go reports a junction as irregular, not as a link.
func TestJunctionKept(t *testing.T) {
	tmp := tree(t)
	site := filepath.Join(tmp, "repo", "site")
	// The copy makes a symbolic link, which needs a right a plain account may not hold.
	if err := os.Symlink(site, filepath.Join(tmp, "probe")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(site, "j"), filepath.Join(site, "css")).CombinedOutput(); err != nil {
		t.Skipf("no junction here: %v %s", err, out)
	}
	t.Chdir(filepath.Join(tmp, "repo"))
	twice(t, map[string]string{"src": "site", "dest": filepath.Join(tmp, "keep"), "localFollow": "false"})
	fi, err := os.Lstat(filepath.Join(tmp, "keep", "site", "j"))
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the junction was copied as a folder, not made again as a link: %v", err)
	}
}
