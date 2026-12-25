// SPDX-License-Identifier: Apache-2.0

// LinuxShell runs shell commands with /bin/sh, or the shell given, on the agent's machine.
package main

import (
	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error { return run(r, cmdrun.Run) })
}
