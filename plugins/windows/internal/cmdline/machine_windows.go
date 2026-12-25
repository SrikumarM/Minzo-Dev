// SPDX-License-Identifier: Apache-2.0

package cmdline

import (
	"errors"
	"os"
	"os/exec"
	"unicode/utf16"

	"golang.org/x/sys/windows"

	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/task"
)

// Machine is the real machine.
type Machine struct{}

func (Machine) Run(r *task.Run, c cmdrun.Cmd) (cmdrun.Result, error) { return cmdrun.Run(r, c) }

func (Machine) IsDir(path string) (bool, error) {
	fi, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil && fi.IsDir(), err
}

func (Machine) LookPath(name string) (string, error) { return exec.LookPath(name) }

// Decode reads b with MultiByteToWideChar, which knows every code page installed on the machine.
func (Machine) Decode(cp uint32, b []byte) (string, error) {
	n, err := windows.MultiByteToWideChar(cp, 0, &b[0], int32(len(b)), nil, 0)
	if err != nil {
		return "", err
	}
	u := make([]uint16, n)
	if n, err = windows.MultiByteToWideChar(cp, 0, &b[0], int32(len(b)), &u[0], n); err != nil {
		return "", err
	}
	return string(utf16.Decode(u[:n])), nil
}
