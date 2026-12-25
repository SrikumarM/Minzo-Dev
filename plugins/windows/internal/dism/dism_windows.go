// SPDX-License-Identifier: Apache-2.0

//go:build windows

package dism

import (
	"errors"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// Machine is the real machine.
type Machine struct{}

func (Machine) Elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

func (Machine) Dism(args ...string) (string, int, error) { return System32("dism.exe", args...) }

// System32 runs a program of the system folder, never one found on PATH, with no shell, and returns its
// output and exit code. Standard input is empty, so a program that asks a question reads no answer.
func System32(name string, args ...string) (string, int, error) {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return "", -1, err
	}
	out, err := exec.Command(filepath.Join(dir, name), args...).CombinedOutput()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return string(out), ee.ExitCode(), nil
	}
	if err != nil {
		return "", -1, err
	}
	return string(out), 0, nil
}
