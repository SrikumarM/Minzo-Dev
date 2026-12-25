// SPDX-License-Identifier: Apache-2.0

//go:build windows

package winps

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"
)

func init() { launch = runPowershell }

// runPowershell runs Windows PowerShell 5.1. When ctx ends, powershell.exe is killed and WaitDelay stops
// the wait even if a program it started still holds the output pipes open.
// shortcut: programs the script started (such as dism.exe) are not killed with it; put the process in a
// job object if a task starts long-running programs.
func runPowershell(ctx context.Context, command string, env []string) (stdout, stderr []byte, code int, err error) {
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive",
		"-ExecutionPolicy", "Bypass", "-EncodedCommand", command)
	cmd.Env = append(os.Environ(), env...)
	cmd.WaitDelay = 5 * time.Second
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return out.Bytes(), errOut.Bytes(), 0, nil
	case errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil:
		// powershell.exe ended; only a program it left behind kept the pipes open.
		return out.Bytes(), errOut.Bytes(), cmd.ProcessState.ExitCode(), nil
	case errors.As(err, &exit):
		return out.Bytes(), errOut.Bytes(), exit.ExitCode(), nil
	case errors.Is(err, exec.ErrNotFound):
		return nil, nil, -1, errors.New("Windows PowerShell (powershell.exe) is not on this agent's PATH")
	default:
		return out.Bytes(), errOut.Bytes(), -1, fmt.Errorf("powershell.exe: %w", err)
	}
}
