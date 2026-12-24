// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProgram(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "My App")
	os.Mkdir(dir, 0o755)
	exe := filepath.Join(dir, "uninst.exe")
	os.WriteFile(exe, nil, 0o755)
	for _, cmdline := range []string{`"` + exe + `" /S`, exe + ` /S /quiet`, exe} {
		if got, err := program(cmdline); err != nil || got != exe {
			t.Errorf("program(%q) = %q, %v; want %q", cmdline, got, err, exe)
		}
	}
	if _, err := program(filepath.Join(dir, "none.exe") + " /S"); err == nil {
		t.Error("found a missing program")
	}
}
