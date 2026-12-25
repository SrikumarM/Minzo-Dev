// SPDX-License-Identifier: Apache-2.0

// WinInitializeDisk initializes an empty disk of the agent's machine with a partition style.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
