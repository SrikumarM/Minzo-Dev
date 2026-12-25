// SPDX-License-Identifier: Apache-2.0

// WinEventlog creates, changes, clears or removes a classic event log and its sources on the agent's machine.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open) })
}
