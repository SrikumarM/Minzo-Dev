// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type winCopier struct{}

func open() copier { return winCopier{} }

func (winCopier) Stat(p string) (bool, bool, error) {
	fi, err := os.Stat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return true, fi.IsDir(), nil
}

// Robocopy runs robocopy.exe from the Windows folder, never one found on PATH, with each value as its own
// argument and no shell. Exit codes below 16 are robocopy's own report, so they are returned, not errors.
func (winCopier) Robocopy(args []string) (int, string, error) {
	exe := filepath.Join(systemRoot(), "System32", "robocopy.exe")
	if _, err := os.Stat(exe); err != nil {
		return 0, "", fmt.Errorf("robocopy.exe was not found at %s; this task needs it (it comes with Windows)", exe)
	}
	cmd := exec.Command(exe, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		if code = exit.ExitCode(); code < 0 {
			return 0, "", fmt.Errorf("robocopy.exe: %w", err)
		}
	case err != nil:
		return 0, "", fmt.Errorf("run robocopy.exe: %w", err)
	}
	out := decode(stdout.Bytes())
	if e := strings.TrimSpace(stderr.String()); e != "" {
		out += "\n" + e
	}
	return code, out, nil
}
