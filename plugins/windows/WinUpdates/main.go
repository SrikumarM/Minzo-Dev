// SPDX-License-Identifier: Apache-2.0

// WinUpdates searches for, downloads or installs Windows updates through the Windows Update Agent
// on the agent's machine. It never restarts the machine; it sets rebootRequired instead.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
