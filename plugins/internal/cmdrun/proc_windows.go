// SPDX-License-Identifier: Apache-2.0

package cmdrun

import (
	"context"
	"errors"
	"os/exec"
	"syscall"
)

// command builds the process for c: Line goes to the program as written, so its quoting is kept.
// shortcut: a timeout stops only the command, not programs it started; put it in a job object when a task needs that.
func command(ctx context.Context, c Cmd) (*exec.Cmd, error) {
	if c.Line == "" {
		return exec.CommandContext(ctx, c.Argv[0], c.Argv[1:]...), nil
	}
	name := program(c.Line)
	if name == "" {
		return nil, errors.New("the command line names no program")
	}
	cmd := exec.CommandContext(ctx, name)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: c.Line}
	return cmd, nil
}
