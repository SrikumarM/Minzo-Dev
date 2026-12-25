// SPDX-License-Identifier: Apache-2.0

// WinComputerDescription sets the agent machine's description and its registered owner and organization.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
