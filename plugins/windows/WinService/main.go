// SPDX-License-Identifier: Apache-2.0

// WinService brings a Windows service on the agent's machine to the wanted state and start mode.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
