// SPDX-License-Identifier: Apache-2.0

// WinPartition creates, changes or removes a partition of a disk of the agent's machine.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
