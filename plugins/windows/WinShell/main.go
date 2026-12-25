// SPDX-License-Identifier: Apache-2.0

// WinShell runs a script on the agent's Windows machine with PowerShell, cmd or another program.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
