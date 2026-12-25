// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"time"
)

type winShell struct{}

func open() shell { return winShell{} }

// Run runs the PowerShell program. WaitDelay ends the wait when the program has ended but one it started
// still holds the output pipes open.
// shortcut: programs the script started are not stopped with it; use a job object if that is needed.
func (winShell) Run(exe string, args []string, dir string, stdin []byte) ([]byte, []byte, int, error) {
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.WaitDelay = 5 * time.Second
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return out.Bytes(), errOut.Bytes(), 0, nil
	case errors.Is(err, exec.ErrWaitDelay):
		return out.Bytes(), errOut.Bytes(), cmd.ProcessState.ExitCode(), nil
	case errors.As(err, &exit):
		return out.Bytes(), errOut.Bytes(), exit.ExitCode(), nil
	case errors.Is(err, exec.ErrNotFound):
		return nil, nil, -1, fmt.Errorf("%s is not on this agent's PATH; install it or choose the other PowerShell in the input executable", exe)
	default:
		return nil, nil, -1, fmt.Errorf("%s: %w", exe, err)
	}
}
