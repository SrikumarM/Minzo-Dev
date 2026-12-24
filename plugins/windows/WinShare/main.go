// SPDX-License-Identifier: Apache-2.0

// WinShare creates, changes or removes an SMB file share on the agent's machine.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
