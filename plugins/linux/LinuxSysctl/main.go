// SPDX-License-Identifier: Apache-2.0

// LinuxSysctl sets a kernel parameter on the agent's machine and keeps it in a sysctl file.
package main

import (
	"os"

	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error { return run(r, machine{isRoot: func() bool { return os.Geteuid() == 0 }}) })
}
