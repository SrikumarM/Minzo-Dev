// SPDX-License-Identifier: Apache-2.0

// LinuxLimits keeps one pam_limits entry in a limits file on the agent's machine.
package main

import (
	"os"

	"minzo.dev/plugins/internal/task"
)

func main() {
	task.Main(func(r *task.Run) error { return run(r, "/", os.Geteuid() == 0) })
}
