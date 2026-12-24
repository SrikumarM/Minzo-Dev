// SPDX-License-Identifier: Apache-2.0

// WinUser brings a local user account on the agent's machine, and its local groups, to the wanted state.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
