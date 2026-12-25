// SPDX-License-Identifier: Apache-2.0

// WinUpdates searches for, downloads or installs Windows updates through the Windows Update Agent
// on the agent's machine. It sets rebootRequired, and with reboot true asks the agent to restart
// the machine after the job ends.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
