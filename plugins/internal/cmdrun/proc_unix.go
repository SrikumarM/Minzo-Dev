// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package cmdrun

import (
	"context"
	"errors"
	"os/exec"
	"syscall"
)

// command builds the process for c: Line is split into words, as no shell runs it.
func command(ctx context.Context, c Cmd) (*exec.Cmd, error) {
	argv := c.Argv
	if c.Line != "" {
		var err error
		if argv, err = split(c.Line); err != nil {
			return nil, err
		}
		if len(argv) == 0 {
			return nil, errors.New("the command line has no words")
		}
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	if c.Timeout > 0 {
		// A timeout stops the command's whole process group, so the children of a shell stop too.
		// Only with a timeout: otherwise the command stays in the task's group, where an agent that
		// stops the task's group still reaches it.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	}
	return cmd, nil
}
