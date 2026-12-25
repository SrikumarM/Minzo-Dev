// SPDX-License-Identifier: Apache-2.0

// WinPowershell runs a PowerShell script on the agent's machine; the script reports through an $mz object
// whether it changed anything, whether it failed, and a result for later steps.
package main

import "minzo.dev/plugins/internal/task"

func main() {
	task.Main(func(r *task.Run) error { return run(r, open()) })
}
